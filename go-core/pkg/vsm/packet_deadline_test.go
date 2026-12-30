package vsm

import (
	"errors"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"sherme-core/pkg/proto"
)

func TestPacketAdapterExpiredDeadline(t *testing.T) {
	cc := newPacketClientConn(nil, nil, nil, [proto.PacketSIDLen]byte{}, t.Context(), 0, 0)
	defer cc.Abort()
	y := &packetYamuxConn{client: cc}
	cc.readRemain = []byte("a")
	if err := y.SetDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if n, err := y.Read(b[:]); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("expired buffered Read = %d, %v", n, err)
	}
	if n, err := y.Write(b[:]); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("expired small Write = %d, %v", n, err)
	}
	if n, err := y.Write(make([]byte, proto.PacketMinChunkSize)); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("expired full Write = %d, %v", n, err)
	}
	if len(cc.pending)+len(cc.queue) != 0 || string(cc.readRemain) != "a" {
		t.Fatal("expired I/O changed buffers")
	}
	if err := y.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if n, err := y.Read(b[:]); n != 1 || err != nil || b[0] != 'a' {
		t.Fatalf("read after reset = %d, %v, %q", n, err, b)
	}
	if n, err := y.Write(b[:]); n != 1 || err != nil {
		t.Fatalf("write after reset = %d, %v", n, err)
	}
}

func TestPacketAdapterDeadlineChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cc := newPacketClientConn(nil, nil, nil, [proto.PacketSIDLen]byte{}, t.Context(), 0, 0)
		defer cc.Abort()
		y := &packetYamuxConn{client: cc}
		cc.queue = make([]queuedChunk, packetMaxQueueChunks)
		r, w := make(chan error, 1), make(chan error, 1)
		go func() { _, err := y.Read(make([]byte, 1)); r <- err }()
		go func() { _, err := y.Write(make([]byte, proto.PacketMinChunkSize)); w <- err }()
		synctest.Wait()
		if err := y.SetDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if err := y.SetWriteDeadline(time.Time{}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		select {
		case err := <-r:
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal(err)
			}
		default:
			t.Fatal("blocked read missed updated deadline")
		}
		select {
		case err := <-w:
			t.Fatalf("cleared write deadline fired: %v", err)
		default:
		}
		if err := y.SetWriteDeadline(time.Now()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case err := <-w:
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal(err)
			}
		default:
			t.Fatal("blocked write missed updated deadline")
		}
	})
}
