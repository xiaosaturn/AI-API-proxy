package main

import (
	"context"
	"testing"
	"time"
)

type recoveryFixture struct{ calls chan time.Duration }

func (f recoveryFixture) MarkStaleReservations(ctx context.Context, age time.Duration) (int64, error) {
	if _, ok := ctx.Deadline(); !ok {
		panic("missing recovery deadline")
	}
	f.calls <- age
	return 0, nil
}

func TestReservationRecoveryRepeatsAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := recoveryFixture{calls: make(chan time.Duration, 10)}
	done := make(chan struct{})
	go func() { defer close(done); runReservationRecovery(ctx, f, 10*time.Millisecond, 15*time.Minute) }()
	for i := 0; i < 2; i++ {
		select {
		case age := <-f.calls:
			if age != 15*time.Minute {
				t.Fatal("wrong age")
			}
		case <-time.After(time.Second):
			t.Fatal("worker did not run repeatedly")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
	if reservationStaleAge(20*time.Minute, time.Minute) != 25*time.Minute {
		t.Fatal("can recover active long-running request")
	}
}
