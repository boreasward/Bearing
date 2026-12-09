package handler_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/agent"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/clients"
	agentclient "github.com/boreasward/Bearing/backend/internal/clients/agent"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
)

var leaseDay = basis.DateOf(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC))

// leaseHarness counts the attempts started and the runtime each was asked for.
func leaseHarness(t *testing.T) (*harness, *[]runtime.Spec, agentclient.Client) {
	t.Helper()
	asked := &[]runtime.Spec{}
	h := newHarness(t, func(d *agent.Deps) {
		realTools(t, d)
		d.Runtimes = func(spec runtime.Spec) (runtime.Runtime, error) {
			*asked = append(*asked, spec)
			return scripted(func(context.Context, runtime.RunInput, chan<- runtime.Event) error {
				return errors.New("no model here")
			}), nil
		}
	})
	h.exec("DELETE FROM v3_settings")
	h.exec("INSERT INTO v3_settings (key, value) VALUES ('runtime', 'fake'), ('provider', 'p'), ('model', 'm')")
	server := httptest.NewServer(h.engine)
	t.Cleanup(server.Close)
	return h, asked, agentclient.New(server.URL, nil)
}

func refusedAs(t *testing.T, err error, code string) {
	t.Helper()
	var refused *clients.StatusError
	if !errors.As(err, &refused) || refused.Status != http.StatusConflict ||
		!strings.Contains(string(refused.Body), `"`+code+`"`) {
		t.Errorf("want 409 %s, got %v", code, err)
	}
}

// AC-30: the caller that holds the lock gets its session run; nobody else gets past the lock.
func TestBriefRunUnderCallerLease(t *testing.T) {
	h, asked, client := leaseHarness(t)
	lease, release, err := runlock.AcquireLease(h.base)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// no lease: another session holds the lock. A lease that does not verify is refused as such (R5-S4).
	for name, c := range map[string]struct{ token, code string }{
		"no lease":      {"", "brief_running"},
		"a wrong lease": {strings.Repeat("0", 64), "lease_invalid"},
	} {
		_, err := client.BriefRun(context.Background(), agentclient.BriefRunRequest{Session: leaseDay, Lease: c.token})
		t.Log(name)
		refusedAs(t, err, c.code)
	}
	if len(*asked) != 0 {
		t.Fatalf("a refused request started a runtime %d times", len(*asked))
	}
	result, err := client.BriefRun(context.Background(),
		agentclient.BriefRunRequest{Session: leaseDay, Lease: lease.Token})
	if err != nil {
		t.Fatal(err)
	}
	if result.Attempts != 1 || result.Error == nil || *result.Error != "no model here" || len(result.Agenda) == 0 {
		t.Errorf("%+v", result)
	}
	if kind, held := runlock.Holder(h.base); !held || kind != "brief" {
		t.Errorf("the caller's lock was let go: %q %v", kind, held)
	}
}

// A spec and a budget given with the request are used instead of the settings page's.
func TestBriefRunSpecOverride(t *testing.T) {
	h, asked, client := leaseHarness(t)
	h.exec("DELETE FROM v3_settings")
	given := &agentclient.Spec{Runtime: "fake", Provider: "tp", Model: "tm"}
	zero := 0
	result, err := client.BriefRun(context.Background(),
		agentclient.BriefRunRequest{Session: leaseDay, Spec: given, BudgetSeconds: &zero})
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || (*asked)[0] != (runtime.Spec{Runtime: "fake", Provider: "tp", Model: "tm"}) {
		t.Errorf("asked for %+v", *asked)
	}
	if result.Attempts != 0 || result.Error == nil || *result.Error != "预算耗尽" {
		t.Errorf("a budget of nothing: %+v", result)
	}
	for _, body := range []string{
		`{"session":"2026-11-04","spec":{"runtime":"fake","provider":"p"}}`,
		`{"session":"2026-11-04","spec":"fake"}`,
		`{"session":"2026-11-04","budget_seconds":"60"}`,
		`{"session":"2026-11-04","budget_seconds":-1}`,
		`{"session":"2026-11-04","lease":5}`,
	} {
		response := h.send("POST", "/internal/brief/run", body)
		if response.Code != 400 {
			t.Errorf("%s: %d %s", body, response.Code, response.Body)
		}
	}
}

// TestHelperHoldLease is not a test: it is the process that is killed while holding a lease.
func TestHelperHoldLease(t *testing.T) {
	base := os.Getenv("HANDLER_HELPER_BASE")
	if base == "" {
		t.Skip("helper process only")
	}
	lease, _, err := runlock.AcquireLease(base)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = os.Stdout.WriteString("token " + lease.Token + "\n")
	time.Sleep(time.Minute)
}

// Review focus 1: the holder of a lease is killed and another daily run (Python writes "brief" too) takes the lock.
func TestBriefRunLeaseRejectedWhenHolderDied(t *testing.T) {
	h, asked, client := leaseHarness(t)
	helper := exec.Command(os.Args[0], "-test.run=^TestHelperHoldLease$")
	helper.Env = append(os.Environ(), "HANDLER_HELPER_BASE="+h.base)
	out, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	_ = helper.Process.Kill()
	_ = helper.Wait()
	token, found := strings.CutPrefix(strings.TrimSpace(line), "token ")
	if err != nil || !found {
		t.Fatalf("helper said %q %v", line, err)
	}
	release, err := runlock.Acquire(h.base, "brief")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, err = client.BriefRun(context.Background(), agentclient.BriefRunRequest{Session: leaseDay, Lease: token})
	refusedAs(t, err, "lease_invalid") // not brief_running: the caller claimed a lock it no longer holds
	if len(*asked) != 0 {
		t.Error("a runtime started under a dead holder's lease")
	}
}

// AC-32, the agent's side: a caller that goes away ends the session and its Pi.
func TestBriefRunCallerGoneCancels(t *testing.T) {
	binary := fakePi(t)
	h := newHarness(t, func(d *agent.Deps) {
		realTools(t, d)
		d.Runtimes = func(runtime.Spec) (runtime.Runtime, error) { return runtime.NewPi(binary), nil }
	})
	h.exec("DELETE FROM v3_settings")
	h.exec("INSERT INTO v3_settings (key, value) VALUES ('runtime', 'pi'), ('provider', 'p'), ('model', 'm')")
	record := filepath.Join(t.TempDir(), "record.json")
	script, err := json.Marshal(map[string]any{"record": record, "hang": true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.deps.PiDir, "fake.json"), script, 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h.engine)
	defer server.Close()
	lease, release, err := runlock.AcquireLease(h.base)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	done := make(chan error, 1)
	go func() {
		_, err := agentclient.New(server.URL, nil).BriefRun(ctx,
			agentclient.BriefRunRequest{Session: leaseDay, Lease: lease.Token})
		done <- err
	}()
	var seen struct {
		Pid int `json:"pid"`
	}
	waitFor(t, "Pi", func() bool {
		data, err := os.ReadFile(record)
		return err == nil && json.Unmarshal(data, &seen) == nil && seen.Pid > 0
	})
	leave()
	if err := <-done; err == nil || !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	waitFor(t, "Pi to be gone", func() bool { return syscall.Kill(seen.Pid, 0) == syscall.ESRCH })
}
