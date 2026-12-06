package dbtest

import "testing"

func TestRequireDisposable(t *testing.T) {
	for _, ok := range []string{
		"postgresql://test@127.0.0.1:55433/workbench_test",
		"postgres://test@localhost:55433/workbench_test",
	} {
		if why := requireDisposable(ok); why != "" {
			t.Errorf("%s refused: %s", ok, why)
		}
	}
	for _, bad := range []string{
		"postgresql://test@127.0.0.1:5432/workbench_test",
		"postgresql://test@db.example.invalid:55433/workbench_test",
		"postgresql://test@127.0.0.1:55433/workbench_test?host=db.example.invalid",
		"postgresql://test@127.0.0.1:55433,db.example.invalid:5432/workbench_test",
		"host=127.0.0.1 port=55433 dbname=workbench_test",
	} {
		if requireDisposable(bad) == "" {
			t.Errorf("%s accepted", bad)
		}
	}
}
