package vsm

import (
	"context"
	"errors"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"sherme-core/pkg/proto"
)

func TestPacketShaperSharedBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := &mockPacketTransport{onPost: func(ctx context.Context, _, _ uint64, _ []byte) error {
			<-ctx.Done()
			return ctx.Err()
		}}
		cc := newPacketClientConn(tr, nil, newTestSessionKeys(t), proto.NewPacketSID(), t.Context(), 0, 0)
		cc.drainTimeout = 350 * time.Millisecond
		cc.startWorkers(false, t.Context())
		defer cc.Abort()
		// Fill the POST window, one reserved chunk and the queue.
		full := make([]byte, (packetInFlightWindow+1+packetMaxQueueChunks)*proto.PacketMinChunkSize)
		if n, err := cc.Write(full); n != len(full) || err != nil {
			t.Fatalf("fill = %d, %v", n, err)
		}
		synctest.Wait()
		if _, err := cc.Write(make([]byte, proto.PacketMinChunkSize-2)); err != nil {
			t.Fatal(err)
		}
		s := proto.NewShapedConn(&packetYamuxConn{client: cc}, proto.ShaperBalanced)
		for i := 0; i < 2; i++ {
			if n, err := s.Write([]byte{1}); n != 1 || err != nil {
				t.Fatalf("small write = %d, %v", n, err)
			}
		}
		start := time.Now()
		err := s.Close()
		if elapsed := time.Since(start); elapsed != cc.drainTimeout {
			t.Errorf("outer Close took %v, want %v", elapsed, cc.drainTimeout)
		}
		if !errors.Is(err, os.ErrDeadlineExceeded) || !errors.Is(err, ErrDrainTimeout) {
			t.Errorf("missing flush or drain error: %v", err)
		}
		if again := s.Close(); again != err {
			t.Errorf("second Close = %v, first = %v", again, err)
		}
		<-cc.workersDone
	})
}

func TestPacketShaperWriteCounts(t *testing.T) {
	for _, size := range []int{1, 2048} {
		cc := newPacketClientConn(nil, nil, nil, proto.NewPacketSID(), t.Context(), 0, 0)
		s := proto.NewShapedConn(&packetYamuxConn{client: cc}, proto.ShaperBalanced)
		if err := s.SetWriteDeadline(time.Now().Add(-time.Second)); err != nil {
			t.Fatal(err)
		}
		if n, err := s.Write(make([]byte, size)); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("expired Write(%d) = %d, %v", size, n, err)
		}
		_ = s.Close()
	}
}

func TestPacketShaperPartialWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cc := newPacketClientConn(nil, nil, nil, proto.NewPacketSID(), t.Context(), 0, 0)
		cc.queue = make([]queuedChunk, packetMaxQueueChunks-1)
		s := proto.NewShapedConn(&packetYamuxConn{client: cc}, proto.ShaperBalanced)
		defer s.Close()
		// Expire before the first flusher tick. Mutex waits stop synctest's clock.
		if err := s.SetWriteDeadline(time.Now().Add(100 * time.Microsecond)); err != nil {
			t.Fatal(err)
		}
		for _, data := range []string{"a", "bc"} {
			if n, err := s.Write([]byte(data)); n != len(data) || err != nil {
				t.Fatalf("prefix = %d, %v", n, err)
			}
		}
		n, err := s.Write(make([]byte, 2*proto.PacketMinChunkSize))
		if n != proto.PacketMinChunkSize-3 || !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("partial Write = %d, %v", n, err)
		}
		if got := string(cc.queue[packetMaxQueueChunks-1].data[:3]); got != "abc" {
			t.Fatalf("prefix = %q", got)
		}
	})
}
