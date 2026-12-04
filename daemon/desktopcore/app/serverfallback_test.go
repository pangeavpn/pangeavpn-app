package app

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
)

func TestBuildServerRetryOrder(t *testing.T) {
	load := func(f float64) *float64 { return &f }
	servers := []RetryServer{
		{"eu-west-1", load(20)},
		{"us-east-1", load(80)},
		{"us-east-2", load(10)},
		{"ap-south-1", load(30)},
	}
	if got := BuildServerRetryOrder(servers, "us-east-1"); !slices.Equal(got, []string{"us-east-1", "us-east-2", "ap-south-1", "eu-west-1"}) {
		t.Errorf("in region: %q", got)
	}
	if got := BuildServerRetryOrder(servers[:3], "ap-south-1"); !slices.Equal(got, []string{"eu-west-1", "us-east-2", "us-east-1"}) {
		t.Errorf("region gone: %q", got)
	}
	// No load, NaN and Infinity rank as 100, after 99 and stably among themselves.
	odd := []RetryServer{{"x-1", nil}, {"x-2", load(math.NaN())}, {"x-3", load(99)}, {"x-4", load(math.Inf(1))}}
	if got := BuildServerRetryOrder(odd, "y-1"); !slices.Equal(got, []string{"x-3", "x-1", "x-2", "x-4"}) {
		t.Errorf("odd loads: %q", got)
	}
	// An initial server the hub no longer lists still goes first in its region.
	if got := BuildServerRetryOrder(servers, "us-east-9"); !slices.Equal(got, []string{"us-east-9", "us-east-2", "us-east-1", "ap-south-1", "eu-west-1"}) {
		t.Errorf("unlisted initial: %q", got)
	}
}

func TestRunServerFallback(t *testing.T) {
	ctx := context.Background()
	retryable := errors.New("retryable")
	var tried []string
	attempt := func(_ context.Context, id string, index int) (string, error) {
		tried = append(tried, id)
		if index < 2 {
			return "", retryable
		}
		return id + "!", nil
	}
	isRetryable := func(_ context.Context, err error) (bool, error) { return err == retryable, nil }
	res, err := RunServerFallback(ctx, []string{"a", "b", "c"}, attempt, isRetryable)
	if err != nil || res.ServerID != "c" || res.Value != "c!" || !slices.Equal(tried, []string{"a", "b", "c"}) {
		t.Fatalf("got %+v %v %q", res, err, tried)
	}
	// The last failure comes back as is, even when retryable.
	if _, err := RunServerFallback(ctx, []string{"a"}, attempt, isRetryable); err != retryable {
		t.Fatalf("got %v", err)
	}
	if _, err := RunServerFallback(ctx, nil, attempt, isRetryable); err == nil || err.Error() != "A connection attempt requires at least one server" {
		t.Fatalf("got %v", err)
	}
	// isRetryable's own failure ends the run.
	boom := errors.New("boom")
	_, err = RunServerFallback(ctx, []string{"a", "b"}, attempt, func(context.Context, error) (bool, error) { return false, boom })
	if err != boom {
		t.Fatalf("got %v", err)
	}
}
