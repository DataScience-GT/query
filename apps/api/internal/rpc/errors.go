package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"strings"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect"
)

// expected are the codes a caller can cause: a refusal, not a fault. They log
// as warn and everything else as error.
var expected = map[connect.Code]bool{
	connect.CodeInvalidArgument:    true, // BAD_REQUEST
	connect.CodeAlreadyExists:      true, // CONFLICT
	connect.CodeAborted:            true, // CONFLICT
	connect.CodePermissionDenied:   true, // FORBIDDEN
	connect.CodeNotFound:           true,
	connect.CodeFailedPrecondition: true, // PRECONDITION_FAILED
	connect.CodeResourceExhausted:  true, // TOO_MANY_REQUESTS
	connect.CodeUnauthenticated:    true, // UNAUTHORIZED
}

// errorLine is the one JSON line a failed call writes. Stack is set for a panic
// only, because a Go error carries none.
type errorLine struct {
	Level   string  `json:"level"`
	Event   string  `json:"event"`
	Path    string  `json:"path"`
	Code    string  `json:"code"`
	Message string  `json:"message"`
	UserID  *string `json:"userId"`
	Role    *string `json:"role"`
	Stack   string  `json:"stack,omitempty"`
}

// logLine writes line as JSON on its own line. A nil log discards it.
func logLine(log io.Writer, line errorLine) {
	if log != nil {
		_ = json.NewEncoder(log).Encode(line)
	}
}

type panicError struct {
	value any
	stack []byte
}

func (p *panicError) Error() string { return fmt.Sprintf("panic: %v", p.value) }

// failures is the first interceptor inside the observability one. It starts the
// call that the access interceptors fill in, turns a panic into an error, logs
// every error as an `rpc.error` line, and replaces whatever the client may not
// see with a bare Internal.
func failures(log io.Writer) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			c := &call{}
			res, err := recovered(context.WithValue(ctx, callKey{}, c), req, next)
			if err == nil {
				return res, nil
			}
			shown := public(err)
			line := errorLine{
				Level:   "error",
				Event:   "rpc.error",
				Path:    strings.TrimPrefix(req.Spec().Procedure, "/"),
				Code:    shown.Code().String(),
				Message: err.Error(),
			}
			if ce := new(*connect.Error); errors.As(err, ce) {
				line.Message = (*ce).Message()
			}
			if expected[shown.Code()] {
				line.Level = "warn"
			}
			if c.caller != nil {
				line.UserID = &c.caller.ID
				if c.caller.Admin != nil {
					line.Role = &c.caller.Admin.Role
				}
			}
			if p, ok := errors.AsType[*panicError](err); ok {
				line.Stack = string(p.stack)
			}
			logLine(log, line)
			return nil, shown
		}
	}
}

// recovered calls next and returns a panic in it as an error.
func recovered(ctx context.Context, req connect.AnyRequest, next connect.UnaryFunc) (res connect.AnyResponse, err error) {
	defer func() {
		if v := recover(); v != nil {
			if e, ok := v.(error); ok && errors.Is(e, http.ErrAbortHandler) {
				panic(v) // net/http's way to abort a response; not a fault
			}
			res, err = nil, &panicError{value: v, stack: debug.Stack()}
		}
	}()
	return next(ctx, req)
}

// public is what the client sees. A message reaches the client only when it
// was written for the client: built by Refuse, or protovalidate's violations.
// Every other connect error keeps its code and loses its message, because
// handlers wrap driver errors in codes such as NotFound, and the message would
// carry the SQL. Internal, Unknown and DataLoss, and any error that is not a
// connect error, become a bare Internal. The log line has the detail.
func public(err error) *connect.Error {
	var ce *connect.Error
	if errors.As(err, &ce) && meantForClient(ce) {
		return ce
	}
	switch {
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, context.DeadlineExceeded)
	case ce != nil && ce.Code() != connect.CodeInternal && ce.Code() != connect.CodeUnknown && ce.Code() != connect.CodeDataLoss:
		return Refuse(ce.Code(), "Request failed.")
	}
	return Refuse(connect.CodeInternal, "An unexpected error occurred")
}

// meantForClient reports whether ce carries a message written for the client.
// Only ce's own cause counts: a Refuse buried in a wrapped error would show the
// text around it, which may carry detail.
func meantForClient(ce *connect.Error) bool {
	switch ce.Unwrap().(type) { //nolint:errorlint // Only the direct cause counts; see above.
	case *shown, *protovalidate.ValidationError:
		return true
	}
	return false
}

// shown marks the cause of an error built by Refuse.
type shown struct{ message string }

func (s *shown) Error() string { return s.message }

// Refuse builds an error whose message the client sees as written. A handler
// uses it for what a caller may read, such as "No such event."; any other
// error it returns keeps its code and loses its message.
func Refuse(code connect.Code, message string) *connect.Error {
	return connect.NewError(code, &shown{message})
}

// NotFound is Refuse for a missing thing the caller may be told about.
func NotFound(message string) *connect.Error { return Refuse(connect.CodeNotFound, message) }

// Forbidden is Refuse for an action the caller's role does not allow.
func Forbidden(message string) *connect.Error { return Refuse(connect.CodePermissionDenied, message) }

// BadRequest is Refuse for a request the caller may be told is wrong.
func BadRequest(message string) *connect.Error { return Refuse(connect.CodeInvalidArgument, message) }

// Conflict is Refuse for a thing that already exists.
func Conflict(message string) *connect.Error { return Refuse(connect.CodeAlreadyExists, message) }

// PreconditionFailed is Refuse for an action the current state of things does not allow.
func PreconditionFailed(message string) *connect.Error {
	return Refuse(connect.CodeFailedPrecondition, message)
}

// N32 is a count of rows of one edition, which fits int32 by a wide margin.
func N32[N int | int64](n N) int32 { return int32(n) } //nolint:gosec // The rows of one edition fit int32 by a wide margin.
