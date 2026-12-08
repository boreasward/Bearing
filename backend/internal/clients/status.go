// Package clients holds what the service clients share.
package clients

import "fmt"

// StatusError is an answer of another service that is not a 200. A 4xx is a refusal worded for the user: the caller
// hands its status and body on unchanged. Anything else means the service could not answer.
type StatusError struct {
	Status      int
	ContentType string
	Body        []byte
}

func (e *StatusError) Error() string { return fmt.Sprintf("answered %d: %.200s", e.Status, e.Body) }

// Refused reports a 4xx.
func (e *StatusError) Refused() bool { return e.Status >= 400 && e.Status < 500 }
