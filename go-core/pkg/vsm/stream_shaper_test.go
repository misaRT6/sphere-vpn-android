package vsm

import (
	"errors"
	"io"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"sherme-core/pkg/proto"
)

func TestStreamShaperFinalFlush(t *testing.T) {
	for _, stalled := range []bool{false, true} {
		name := "healthy"
		if stalled {
			name = "stalled"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, w := io.Pipe()
				defer r.Close()
				stream := proto.NewAEADStreamConn(nil, w, nil, w.Close, "test", true, newTestSessionKeys(t))
				s := proto.NewShapedConn(stream, proto.ShaperBalanced)
				defer s.Close()
				go func() {
					buf := make([]byte, 65536)
					_, _ = r.Read(buf)
					if !stalled {
						_, _ = io.Copy(io.Discard, r)
					}
				}()
				for _, p := range []string{"a", "bc"} {
					if n, err := s.Write([]byte(p)); n != len(p) || err != nil {
						t.Fatalf("write = %d, %v", n, err)
					}
				}
				// Rescue an unbounded write so a regression reports elapsed time.
				rescue := time.AfterFunc(time.Second, func() { _ = r.Close() })
				defer rescue.Stop()
				start := time.Now()
				err := s.Close()
				elapsed := time.Since(start)
				if stalled {
					if elapsed != 200*time.Millisecond || !errors.Is(err, os.ErrDeadlineExceeded) {
						t.Fatalf("stalled Close = %v after %v", err, elapsed)
					}
				} else if sent, _ := stream.TrafficStats(); err != nil || sent != 3 || elapsed != 0 {
					t.Fatalf("healthy Close = %v after %v, sent %d", err, elapsed, sent)
				}
				if again := s.Close(); again != err {
					t.Fatal("Close result changed")
				}
			})
		})
	}
}
