package controller

import (
	"context"
	"errors"
	"log/slog"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Controller-runtime logs the controller and object key when it requeues an
// error. Supply only a local operation and a known reason, never the cause.
type retryError struct {
	operation string
	reason    metav1.StatusReason
}

func (e retryError) Error() string {
	return e.operation + " failed (" + string(e.reason) + "), retrying"
}

func (e retryError) LogValue() slog.Value {
	return slog.GroupValue(slog.String("operation", e.operation), slog.String("reason", string(e.reason)), slog.Bool("retrying", true))
}

func Diagnostic(operation string, err error) error {
	if err == nil {
		return nil
	}
	if e, ok := err.(retryError); ok {
		return e
	}
	// Even Status.reason is a string supplied by the API server.
	reason := apierrors.ReasonForError(err)
	switch reason {
	case metav1.StatusReasonForbidden, metav1.StatusReasonUnauthorized, metav1.StatusReasonInvalid,
		metav1.StatusReasonBadRequest, metav1.StatusReasonAlreadyExists, metav1.StatusReasonConflict,
		metav1.StatusReasonNotFound, metav1.StatusReasonTooManyRequests, metav1.StatusReasonServiceUnavailable,
		metav1.StatusReasonTimeout, metav1.StatusReasonServerTimeout, metav1.StatusReasonInternalError:
	default:
		reason = "Unknown"
		if errors.Is(err, context.DeadlineExceeded) {
			reason = metav1.StatusReasonTimeout
		}
	}
	return retryError{operation, reason}
}
