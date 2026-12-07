package service

import "github.com/boreasward/Bearing/backend/internal/platform/pyapi"

// refused is `raise ValueError(message)` as the routes answer it.
func refused(message string) error { return pyapi.New(message) }
