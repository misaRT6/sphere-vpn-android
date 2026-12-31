package vsm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sherme-core/pkg/camouflage"
	"sherme-core/pkg/proto"
)

type mockPacketTransport struct {
	mu       sync.Mutex
	onPost   func(ctx context.Context, seq uint64, ack uint64, wire []byte) error
	postCnt  atomic.Int64
	gotClose atomic.Bool
}

func (m *mockPacketTransport) PacketPOST(ctx context.Context, _ *camouflage.SessionContext, _ string, seq uint64, ack uint64, wire []byte) error {
	m.postCnt.Add(1)
	if m.onPost != nil {
		return m.onPost(ctx, seq, ack, wire)
	}
	return nil
}

func (m *mockPacketTransport) PacketGET(ctx context.Context, _ *camouflage.SessionContext, _ string, _ uint64, _ string) (*http.Response, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func newTestSessionKeys(t *testing.T) *proto.SessionKeys {
	t.Helper()
	c2s := make([]byte, 32)
	s2c := make([]byte, 32)
	for i := range c2s {
		c2s[i] = byte(i + 1)
		s2c[i] = byte(i + 33)
	}
	keys, err := proto.NewSessionKeysFromRaw(c2s, s2c)
	if err != nil {
		t.Fatalf("NewSessionKeysFromRaw: %v", err)
	}
	keys.V3 = true
	return keys
}

func openTestUplink(keys *proto.SessionKeys, seq uint64, wire []byte) (proto.PacketMsgType, []byte, error) {
	if len(wire) < 4 {
		return 0, nil, fmt.Errorf("wire too short: %d", len(wire))
	}
	n := int(binary.BigEndian.Uint32(wire[:4]))
	if 4+n > len(wire) {
		return 0, nil, fmt.Errorf("wire truncated: header=%d len=%d", n, len(wire))
	}
	plain, err := keys.OpenUplink(seq, wire[4:4+n])
	if err != nil {
		return 0, nil, err
	}
	return proto.DecodePacketMsg(plain)
}

// TestPacketUpWriteFlushFIFOOrder проверяет строгий FIFO-порядок между
// последовательными/конкурентными Write и 10-мс тикером flushPending через ReorderBuffer.
func TestPacketUpWriteFlushFIFOOrder(t *testing.T) {
	keys := newTestSessionKeys(t)
	reorder := proto.NewReorderBuffer(1, proto.MaxReorderWindow, 5*time.Second, 1024)
	defer reorder.Close()

	var acceptedMu sync.Mutex
	var acceptedStream bytes.Buffer

	tr := &mockPacketTransport{
		onPost: func(ctx context.Context, seq uint64, _ uint64, wire []byte) error {
			msgType, data, err := openTestUplink(keys, seq, wire)
			if err != nil {
				return err
			}
			if msgType == proto.PacketMsgClose {
				return nil
			}
			reorder.Push(seq, data)
			return nil
		},
	}

	cc := newPacketClientConn(tr, &camouflage.SessionContext{Channel: "test"}, keys, proto.NewPacketSID(), context.Background(), 0, 0)
	cc.onAccept = func(b []byte) {
		acceptedMu.Lock()
		acceptedStream.Write(b)
		acceptedMu.Unlock()
	}
	cc.startWorkers(false, context.Background())

	// Собираем поток из ReorderBuffer параллельно.
	var recv bytes.Buffer
	var received atomic.Int64 // Only the reader goroutine accesses recv until recvDone.
	recvDone := make(chan struct{})
	go func() {
		defer close(recvDone)
		for {
			select {
			case chunk := <-reorder.Out():
				recv.Write(chunk)
				received.Store(int64(recv.Len()))
			case <-reorder.Done():
				return
			}
		}
	}()

	// 2 параллельных писателя + 10-мс flushPending.
	var wg sync.WaitGroup
	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 120; i++ {
				sz := 17 + (i*997)%40000
				if i%7 == 0 {
					sz = 64 // мелкие записи для срабатывания 10-мс flushPending
				}
				blk := bytes.Repeat([]byte{byte((id*31 + i) % 251)}, sz)
				n, err := cc.Write(blk)
				if err != nil || n != len(blk) {
					t.Errorf("Write(%d): n=%d err=%v", len(blk), n, err)
					return
				}
				if i%15 == 0 {
					time.Sleep(12 * time.Millisecond)
				}
			}
		}(g)
	}
	wg.Wait()

	if err := cc.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	<-cc.workersDone

	// Дадим reorder додренировать канал.
	deadline := time.Now().Add(2 * time.Second)
	acceptedMu.Lock()
	want := append([]byte(nil), acceptedStream.Bytes()...)
	acceptedMu.Unlock()

	for time.Now().Before(deadline) && received.Load() < int64(len(want)) {
		time.Sleep(5 * time.Millisecond)
	}
	reorder.Close()
	<-recvDone

	if recv.Len() != len(want) {
		t.Fatalf("received len=%d, want %d", recv.Len(), len(want))
	}
	if sha256.Sum256(recv.Bytes()) != sha256.Sum256(want) {
		t.Fatalf("FIFO mismatch: SHA-256 of received stream differs from accepted order")
	}
}

// TestPacketUpCloseDrainsTailAndIdempotent проверяет, что хвост < 32 КБ в pending
// гарантированно доставляется при Close(), а повторный Close() ждёт завершения и
// возвращает тот же результат.
func TestPacketUpCloseDrainsTailAndIdempotent(t *testing.T) {
	keys := newTestSessionKeys(t)
	var mu sync.Mutex
	var gotData []byte
	var gotCloseSeq uint64
	var maxDataSeq uint64

	tr := &mockPacketTransport{
		onPost: func(ctx context.Context, seq uint64, _ uint64, wire []byte) error {
			time.Sleep(25 * time.Millisecond) // имитируем RTT, чтобы 2-й Close точно ждал
			msgType, data, err := openTestUplink(keys, seq, wire)
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			if msgType == proto.PacketMsgClose {
				gotCloseSeq = seq
			} else {
				gotData = append(gotData, data...)
				if seq > maxDataSeq {
					maxDataSeq = seq
				}
			}
			return nil
		},
	}

	cc := newPacketClientConn(tr, &camouflage.SessionContext{Channel: "tail"}, keys, proto.NewPacketSID(), context.Background(), 0, 0)
	cc.startWorkers(false, context.Background())

	tail := []byte("small-tail-under-32kb-must-not-be-lost")
	if n, err := cc.Write(tail); err != nil || n != len(tail) {
		t.Fatalf("Write tail: n=%d err=%v", n, err)
	}

	errCh := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { errCh <- cc.Close() }()
	}
	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("Close #%d returned error: %v", i+1, err)
		}
	}
	<-cc.workersDone

	mu.Lock()
	defer mu.Unlock()
	if !bytes.Equal(gotData, tail) {
		t.Fatalf("tail lost: got %q, want %q", string(gotData), string(tail))
	}
	if gotCloseSeq <= maxDataSeq {
		t.Fatalf("close marker seq=%d must be > maxDataSeq=%d", gotCloseSeq, maxDataSeq)
	}
}

// TestPacketUpCloseDrainTimeoutReturnsErr проверяет единый бюджет drainTimeout
// (включая ранее запущенные in-flight POST) и сохранение ErrDrainTimeout для повторного Close.
func TestPacketUpCloseDrainTimeoutReturnsErr(t *testing.T) {
	keys := newTestSessionKeys(t)
	tr := &mockPacketTransport{
		onPost: func(ctx context.Context, _ uint64, _ uint64, _ []byte) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}

	cc := newPacketClientConn(tr, &camouflage.SessionContext{Channel: "timeout"}, keys, proto.NewPacketSID(), context.Background(), 0, 0)
	cc.drainTimeout = 150 * time.Millisecond
	cc.startWorkers(false, context.Background())

	// Запускаем in-flight POST (> 32 КБ) и оставляем хвост.
	buf := bytes.Repeat([]byte("A"), proto.PacketMinChunkSize+500)
	if _, err := cc.Write(buf); err != nil {
		t.Fatalf("Write: %v", err)
	}
	time.Sleep(20 * time.Millisecond)

	start := time.Now()
	err1 := cc.Close()
	elapsed := time.Since(start)

	if !errors.Is(err1, ErrDrainTimeout) {
		t.Fatalf("Close err = %v, want ErrDrainTimeout", err1)
	}
	if elapsed < 120*time.Millisecond || elapsed > 1200*time.Millisecond {
		t.Fatalf("Close elapsed = %v, expected within [120ms, 1200ms]", elapsed)
	}

	err2 := cc.Close()
	if !errors.Is(err2, ErrDrainTimeout) {
		t.Fatalf("second Close err = %v, want same ErrDrainTimeout", err2)
	}

	select {
	case <-cc.workersDone:
	case <-time.After(1 * time.Second):
		t.Fatalf("workers did not exit after Close timeout")
	}
}

// TestPacketUpCloseThenAbortPreempts проверяет, что Abort() немедленно прерывает
// зависший Close() с длинным drainTimeout.
func TestPacketUpCloseThenAbortPreempts(t *testing.T) {
	keys := newTestSessionKeys(t)
	tr := &mockPacketTransport{
		onPost: func(ctx context.Context, _ uint64, _ uint64, _ []byte) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}

	cc := newPacketClientConn(tr, &camouflage.SessionContext{Channel: "abort"}, keys, proto.NewPacketSID(), context.Background(), 0, 0)
	cc.drainTimeout = 5 * time.Second
	cc.startWorkers(false, context.Background())

	_, _ = cc.Write([]byte("pending-tail"))

	closeDone := make(chan error, 1)
	start := time.Now()
	go func() { closeDone <- cc.Close() }()

	time.Sleep(50 * time.Millisecond)
	cc.Abort()

	err := <-closeDone
	elapsed := time.Since(start)
	if !errors.Is(err, ErrAborted) {
		t.Fatalf("Close after Abort err = %v, want ErrAborted", err)
	}
	if elapsed > 1*time.Second {
		t.Fatalf("Abort did not preempt Close quickly: elapsed=%v", elapsed)
	}
	select {
	case <-cc.workersDone:
	case <-time.After(1 * time.Second):
		t.Fatalf("workers did not exit after Abort")
	}
}

// TestPacketUpWritePartialOnCloseAndDeadline проверяет точное соответствие
// числа возвращённых байт Write и принятых в очередь при SetWriteDeadline и при Close.
func TestPacketUpWritePartialOnCloseAndDeadline(t *testing.T) {
	keys := newTestSessionKeys(t)
	release := make(chan struct{})
	var deliveredBytes atomic.Int64

	tr := &mockPacketTransport{
		onPost: func(ctx context.Context, seq uint64, _ uint64, wire []byte) error {
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
			msgType, data, err := openTestUplink(keys, seq, wire)
			if err != nil {
				return err
			}
			if msgType == proto.PacketMsgData {
				deliveredBytes.Add(int64(len(data)))
			}
			return nil
		},
	}

	cc := newPacketClientConn(tr, &camouflage.SessionContext{Channel: "partial"}, keys, proto.NewPacketSID(), context.Background(), 0, 0)
	cc.startWorkers(false, context.Background())

	// Забиваем in-flight (8) + 1 на семафоре + bounded queue (64) чанков до переполнения.
	oneChunk := bytes.Repeat([]byte("X"), proto.PacketMinChunkSize)
	totalAccepted := int64(0)
	hitDeadline := false
	for i := 0; i < packetInFlightWindow+packetMaxQueueChunks+10; i++ {
		if err := cc.SetWriteDeadline(time.Now().Add(80 * time.Millisecond)); err != nil {
			t.Fatalf("SetWriteDeadline: %v", err)
		}
		n, err := cc.Write(oneChunk)
		totalAccepted += int64(n)
		if err != nil {
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("expected ErrDeadlineExceeded on full queue, got %v", err)
			}
			hitDeadline = true
			break
		}
	}
	if !hitDeadline {
		t.Fatalf("queue did not hit ErrDeadlineExceeded after %d chunks", packetInFlightWindow+packetMaxQueueChunks+10)
	}

	// Проверяем, что следующий Write с дедлайном немедленно упирается в ErrDeadlineExceeded.
	_ = cc.SetWriteDeadline(time.Now().Add(60 * time.Millisecond))
	n, err := cc.Write(oneChunk)
	if n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("full queue Write = (%d, %v), want (0, ErrDeadlineExceeded)", n, err)
	}

	// Снимаем дедлайн, запускаем блокирующий Write и закрываем соединение.
	_ = cc.SetWriteDeadline(time.Time{})
	writeErrCh := make(chan error, 1)
	go func() {
		wn, werr := cc.Write(oneChunk)
		if wn > 0 {
			atomic.AddInt64(&totalAccepted, int64(wn))
		}
		writeErrCh <- werr
	}()

	time.Sleep(30 * time.Millisecond)
	close(release) // разрешаем POST-ам завершиться в рамках drain
	if cerr := cc.Close(); cerr != nil {
		t.Fatalf("Close after release: %v", cerr)
	}
	werr := <-writeErrCh
	if werr != nil && !errors.Is(werr, net.ErrClosed) {
		t.Fatalf("concurrent Write during Close err = %v, want nil or net.ErrClosed", werr)
	}
	<-cc.workersDone

	if got := deliveredBytes.Load(); got != totalAccepted {
		t.Fatalf("delivered=%d != accepted=%d (data lost or miscounted)", got, totalAccepted)
	}
}

// TestPacketUpWorkersExit1000Cycles проверяет отсутствие утечек горутин на 1000 циклах.
func TestPacketUpWorkersExit1000Cycles(t *testing.T) {
	keys := newTestSessionKeys(t)
	tr := &mockPacketTransport{}

	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	baseG := runtime.NumGoroutine()

	for i := 0; i < 1000; i++ {
		cc := newPacketClientConn(tr, &camouflage.SessionContext{Channel: fmt.Sprintf("c%d", i)}, keys, proto.NewPacketSID(), context.Background(), 0, 0)
		if i%3 == 0 {
			// Сценарий отказа до startWorkers (например ошибка handshake POST).
			cc.Abort()
			continue
		}
		cc.startWorkers(false, context.Background())
		_, _ = cc.Write([]byte("ping"))
		if i%2 == 0 {
			_ = cc.Close()
		} else {
			cc.Abort()
		}
		select {
		case <-cc.workersDone:
		case <-time.After(2 * time.Second):
			t.Fatalf("cycle %d: workers did not exit", i)
		}
	}

	runtime.GC()
	time.Sleep(150 * time.Millisecond)
	afterG := runtime.NumGoroutine()
	if afterG > baseG+15 {
		t.Fatalf("goroutine leak suspected: before=%d after=%d", baseG, afterG)
	}
}
