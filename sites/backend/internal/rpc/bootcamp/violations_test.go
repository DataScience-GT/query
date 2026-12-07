package bootcamp_test

import (
	"errors"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
)

func asConnect(err error, target **connect.Error) bool { return errors.As(err, target) }

// violationMessages are the messages of the buf.validate.Violations detail of err,
// in order: what the client reads for a request that broke a rule.
func violationMessages(err error) []string {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return nil
	}
	var messages []string
	for _, d := range ce.Details() {
		if v, ok := mustValue(d).(*validate.Violations); ok {
			for _, violation := range v.GetViolations() {
				messages = append(messages, violation.GetMessage())
			}
		}
	}
	return messages
}

func mustValue(d *connect.ErrorDetail) any {
	v, err := d.Value()
	if err != nil {
		return nil
	}
	return v
}
