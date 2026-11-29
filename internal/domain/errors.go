package domain

import "errors"

var (
	ErrValidation            = errors.New("validation error")
	ErrNotFound              = errors.New("not found")
	ErrUnauthorized          = errors.New("unauthorized")
	ErrForbidden             = errors.New("forbidden")
	ErrConflict              = errors.New("conflict")
	ErrIdempotencyConflict   = errors.New("idempotency conflict")
	ErrIdempotencyInProgress = errors.New("idempotency request in progress")
	ErrExpired               = errors.New("expired")
	ErrAlreadyConsumed       = errors.New("already consumed")
	ErrInvalidTransition     = errors.New("invalid transition")
	ErrDependency            = errors.New("dependency unavailable")
)
