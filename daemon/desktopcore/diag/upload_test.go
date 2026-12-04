package diag

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestUploadDiagnostics(t *testing.T) {
	send := func(status float64, body any) UploadOptions {
		return UploadOptions{Send: func(context.Context, string, *Payload) (SendResult, error) {
			return SendResult{Status: status, Body: body}, nil
		}}
	}
	for _, c := range []struct {
		opts UploadOptions
		want UploadResult
	}{
		{send(201, map[string]any{"reportCode": " K7M2-9QXD "}), UploadResult{OK: true, ReportCode: "K7M2-9QXD"}},
		{send(413, map[string]any{"error": "too large"}), UploadResult{Reason: "rejected"}},
		{send(201, map[string]any{"reportCode": "not a code!"}), UploadResult{Reason: "rejected"}},
		// As in the TS, a reply without a status compares false both ways.
		{send(math.NaN(), map[string]any{"reportCode": "ABCD"}), UploadResult{OK: true, ReportCode: "ABCD"}},
	} {
		if got := UploadDiagnostics(context.Background(), &Payload{}, c.opts); got != c.want {
			t.Errorf("got %+v, want %+v", got, c.want)
		}
	}
	ms := 10.0
	hung := UploadOptions{TimeoutMs: &ms, Send: func(ctx context.Context, _ string, _ *Payload) (SendResult, error) {
		<-ctx.Done()
		return SendResult{}, errors.New("aborted")
	}}
	if got := UploadDiagnostics(context.Background(), &Payload{}, hung); got.Reason != "unreachable" {
		t.Errorf("a hung hub gave %+v", got)
	}
}
