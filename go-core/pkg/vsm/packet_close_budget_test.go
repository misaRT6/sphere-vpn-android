package vsm

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"sherme-core/pkg/proto"
)

func TestPacketCloseResultAfterLateAbort(t *testing.T) {
	cc := newPacketClientConn(&mockPacketTransport{}, nil, newTestSessionKeys(t), proto.NewPacketSID(), t.Context(), 0, 0)
	cc.startWorkers(false, t.Context())
	if err := cc.Close(); err != nil {
		t.Fatal(err)
	}
	<-cc.workersDone
	cc.Abort()
	if err := cc.Close(); err != nil {
		t.Fatalf("late Abort changed successful Close to %v", err)
	}
}

func TestPacketCloseBudgetAtFullWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := &mockPacketTransport{onPost: func(ctx context.Context, _, _ uint64, _ []byte) error {
			<-ctx.Done()
			return ctx.Err()
		}}
		cc := newPacketClientConn(tr, nil, newTestSessionKeys(t), proto.NewPacketSID(), t.Context(), 0, 0)
		cc.drainTimeout = 150 * time.Millisecond
		cc.startWorkers(false, t.Context())
		defer cc.Abort()
		p := make([]byte, (packetInFlightWindow+1)*proto.PacketMinChunkSize)
		if n, err := cc.Write(p); n != len(p) || err != nil {
			t.Fatalf("Write = %d, %v", n, err)
		}
		synctest.Wait()
		if n := tr.postCnt.Load(); n != packetInFlightWindow {
			t.Fatalf("expected full window, got %d", n)
		}
		result := make(chan error, 1)
		go func() { result <- cc.Close() }()
		synctest.Wait()
		time.Sleep(cc.drainTimeout)
		synctest.Wait()
		select {
		case err := <-result:
			if !errors.Is(err, ErrDrainTimeout) {
				t.Fatalf("Close = %v", err)
			}
		default:
			t.Fatal("Close exceeded budget with full POST window")
		}
		<-cc.workersDone
	})
}
