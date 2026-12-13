package metrics

import (
	"context"
	"time"

	"connectrpc.com/connect"
)

// serverError reports whether a call that ended in code counts as downtime on the
// status page: the 5xx-class codes. A client error (unauthenticated, invalid
// argument, resource exhausted, not found and so on) is the caller's mistake.
func serverError(code connect.Code) bool {
	switch code {
	case connect.CodeUnknown, connect.CodeInternal, connect.CodeDataLoss,
		connect.CodeUnimplemented, connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return true
	}
	return false
}

// Interceptor times every call into RPCDuration and hands its duration to
// sample, with whether it ended in a server error. It is the outermost
// interceptor on purpose: a request the rate limiter rejects is still a request,
// and cheap rejections spiking is the shape of an incident. It sees the error
// the client sees. A nil sample drops the status page's share.
func Interceptor(sample func(d time.Duration, serverError bool)) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			start := time.Now()
			res, err := next(ctx, req)
			d := time.Since(start)
			code := "ok"
			if err != nil {
				code = connect.CodeOf(err).String()
			}
			RPCDuration.WithLabelValues(req.Spec().Procedure, code).Observe(d.Seconds())
			if sample != nil {
				sample(d, err != nil && serverError(connect.CodeOf(err)))
			}
			return res, err
		}
	}
}
