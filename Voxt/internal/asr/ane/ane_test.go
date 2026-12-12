package ane

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sgl-project/sglang-omni/Voxt/internal/asr"
)

// TestMain doubles as a fake voxtnew-ane when ANE_FAKE is set. Per stream: a
// partial per audio frame (the pieces' text, then its bytes so far), a piece per second of audio
// ("s<n>" cumulative), the final at F with the stream's language. Modes:
// late says ready at the first frame, die exits at the first audio, flood
// sends 200 pieces before a final.
func TestMain(m *testing.M) {
	if mode := os.Getenv("ANE_FAKE"); mode != "" {
		fakeServe(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeServe(mode string) {
	out := bufio.NewWriter(os.Stdout)
	say := func(v map[string]any) {
		b, _ := json.Marshal(v)
		_, _ = out.Write(append(b, '\n'))
		_ = out.Flush()
	}
	ready := func() { say(map[string]any{"ev": "ready", "model": "fake"}) }
	if mode != "late" {
		ready()
	}
	type st struct {
		lang  string
		bytes int
		text  string
	}
	streams := map[byte]*st{}
	in := bufio.NewReader(os.Stdin)
	for first := true; ; first = false {
		var h [6]byte
		if _, err := io.ReadFull(in, h[:]); err != nil {
			return
		}
		p := make([]byte, binary.LittleEndian.Uint32(h[2:]))
		if _, err := io.ReadFull(in, p); err != nil {
			return
		}
		if first && mode == "late" {
			ready()
		}
		id := h[1]
		s := streams[id]
		switch h[0] {
		case 'O':
			streams[id] = &st{lang: string(p)}
		case 'A':
			if mode == "die" {
				os.Exit(1)
			}
			before := s.bytes / 32000
			s.bytes += len(p)
			for k := before + 1; k <= s.bytes/32000; k++ {
				s.text = strings.TrimSpace(s.text + fmt.Sprintf(" s%d", k))
				say(map[string]any{"ev": "piece", "stream": id, "text": s.text, "start": k - 1, "end": k})
			}
			say(map[string]any{"ev": "partial", "stream": id, "text": strings.TrimSpace(s.text + " " + fmt.Sprint(s.bytes))})
		case 'F':
			if mode == "flood" {
				for k := range 200 {
					say(map[string]any{"ev": "piece", "stream": id, "text": fmt.Sprint(k), "start": 0, "end": 1})
				}
			}
			say(map[string]any{"ev": "final", "stream": id, "text": s.text + "|" + fmt.Sprint(s.bytes), "lang": s.lang})
			fmt.Fprintf(os.Stderr, "stream %d ends\n", id)
			delete(streams, id)
		case 'X':
			fmt.Fprintf(os.Stderr, "stream %d abandoned\n", id)
			delete(streams, id)
		}
	}
}

// fake is an Engine on the fake process; its log lines go to the returned func.
func fake(t *testing.T, mode string) (*Engine, func() []string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANE_FAKE", mode)
	var mu sync.Mutex
	var logs []string
	e := &Engine{Bin: exe, Dir: "unused", Log: func(s string) { mu.Lock(); logs = append(logs, s); mu.Unlock() }}
	t.Cleanup(e.Close)
	return e, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), logs...) }
}

// waitLog waits for a line with want on the process's standard error, which
// its own goroutine reads.
func waitLog(t *testing.T, logs func() []string, want string) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for !strings.Contains(strings.Join(logs(), "\n"), want) {
		select {
		case <-deadline:
			t.Fatalf("log = %q, want %q", logs(), want)
		case <-time.After(time.Millisecond):
		}
	}
}

// drain reads st's events until it closes.
func drain(t *testing.T, st asr.Stream) []asr.Event {
	t.Helper()
	var evs []asr.Event
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-st.Events():
			if !ok {
				return evs
			}
			evs = append(evs, ev)
		case <-timeout:
			t.Fatal("events did not close")
		}
	}
}

func open(t *testing.T, e *Engine, lang string) asr.Stream {
	t.Helper()
	st, err := e.Open(context.Background(), asr.StreamRequest{Lang: lang})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestStreamsShareTheProcess(t *testing.T) {
	e, logs := fake(t, "ok")
	a, b := open(t, e, "zh-Hans"), open(t, e, "en")
	if pa, pb := a.(*stream).p, b.(*stream).p; pa != pb || a.(*stream).id == b.(*stream).id {
		t.Fatalf("streams on processes %p, %p with ids %d, %d: want one process, two ids", pa, pb, a.(*stream).id, b.(*stream).id)
	}
	_ = a.Send(make([]byte, 48000))
	_ = b.Send(make([]byte, 6400))
	_ = a.Send(make([]byte, 32000))
	_ = a.Finish()
	_ = b.Finish()
	evs := drain(t, a)
	var pieces []asr.Event
	for _, ev := range evs {
		if ev.Kind == asr.EventPiece {
			pieces = append(pieces, ev)
		}
	}
	if len(pieces) != 2 || pieces[0].Text != "s1" || pieces[0].Result.Duration != time.Second ||
		pieces[1].Text != "s1 s2" || pieces[1].Result.Duration != 2*time.Second {
		t.Fatalf("pieces = %+v, want s1 at 1s, s1 s2 at 2s", pieces)
	}
	last := evs[len(evs)-1]
	if last.Kind != asr.EventFinal || last.Text != "s1 s2|80000" || last.Result.Lang != "zh" || last.Result.Duration != 2500*time.Millisecond {
		t.Fatalf("a's last event = %+v, want final s1 s2|80000 in zh over 2.5s", last)
	}
	if last := drain(t, b); last[len(last)-1].Text != "|6400" || last[len(last)-1].Result.Lang != "en" {
		t.Fatalf("b's events = %+v, want final |6400 in en", last)
	}
	if got := a.(asr.Salvager).Salvage(); got != "s1 s2 80000" {
		t.Fatalf("Salvage = %q, want the last partial's text", got)
	}
	waitLog(t, logs, "stream 1 ends")
}

func TestOpenWaitsForTheModels(t *testing.T) {
	e, _ := fake(t, "late")
	// The fake says ready only after a frame: Open's own frame.
	st := open(t, e, "")
	if err := e.Start(context.Background()); err != nil {
		t.Fatalf("Start after ready = %v", err)
	}
	_ = st.Send(make([]byte, 640))
	_ = st.Finish()
	if evs := drain(t, st); evs[len(evs)-1].Text != "|640" {
		t.Fatalf("events = %+v, want final |640", evs)
	}
}

func TestOpenGivesUpWithItsContext(t *testing.T) {
	e, _ := fake(t, "late")
	e.Bin = "/bin/cat" // reads its input, never says ready
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.Open(ctx, asr.StreamRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Open = %v, want context.Canceled", err)
	}
	if n := e.p.open(); n != 0 {
		t.Fatalf("%d streams left open", n)
	}
}

func TestAProcessThatDiesEndsItsStreamsAndRestarts(t *testing.T) {
	e, _ := fake(t, "die")
	st := open(t, e, "")
	first := e.p
	_ = st.Send(make([]byte, 640))
	evs := drain(t, st)
	var ae *asr.Error
	if last := evs[len(evs)-1]; last.Kind != asr.EventError || !errors.As(last.Err, &ae) || !ae.Retryable {
		t.Fatalf("last event = %+v, want a retryable error", last)
	}
	t.Setenv("ANE_FAKE", "ok")
	st = open(t, e, "")
	if e.p == first {
		t.Fatal("Open after the exit reused the dead process")
	}
	_ = st.Finish()
	if evs := drain(t, st); evs[len(evs)-1].Kind != asr.EventFinal {
		t.Fatalf("events = %+v, want a final", evs)
	}
}

func TestCloseAbandonsTheStream(t *testing.T) {
	e, logs := fake(t, "ok")
	st := open(t, e, "")
	st.Close()
	st.Close()
	if evs := drain(t, st); len(evs) != 0 {
		t.Fatalf("events after Close = %+v, want none", evs)
	}
	// The next stream's final comes after the fake read the abandon.
	next := open(t, e, "")
	_ = next.Finish()
	drain(t, next)
	waitLog(t, logs, "stream 1 abandoned")
	if err := st.Send([]byte{1, 2}); err != nil {
		t.Fatalf("Send after Close = %v", err)
	}
}

func TestIdleStopsTheProcess(t *testing.T) {
	e, _ := fake(t, "ok")
	e.Idle = time.Millisecond
	st := open(t, e, "")
	p := e.p
	_ = st.Finish()
	drain(t, st)
	select {
	case <-p.ready:
	default:
		t.Fatal("not ready")
	}
	deadline := time.After(10 * time.Second)
	for p.deadErr() == nil {
		select {
		case <-deadline:
			t.Fatal("the idle process is still up")
		case <-time.After(time.Millisecond):
		}
	}
	if st := open(t, e, ""); st.(*stream).p == p {
		t.Fatal("Open after the stop reused the stopped process")
	}
}

func TestTranscribe(t *testing.T) {
	e, _ := fake(t, "flood")
	// 200 pieces come before the final, and nothing reads them meanwhile.
	res, err := e.Transcribe(context.Background(), asr.FileRequest{Audio: make([]byte, 32000), Format: "pcm", Lang: "ja"})
	if err != nil || res.Text != "s1|32000" || res.Lang != "ja" || res.Duration != time.Second {
		t.Fatalf("Transcribe = %+v, %v; want s1|32000 in ja over 1s", res, err)
	}
	if _, err := e.Transcribe(context.Background(), asr.FileRequest{Format: "wav"}); err == nil {
		t.Fatal("a WAV request was accepted")
	}
}

func TestLangCode(t *testing.T) {
	for in, want := range map[string]string{"zh-Hans": "zh", " EN ": "en", "": "", "ja": "ja"} {
		if got := langCode(in); got != want {
			t.Errorf("langCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestArgs(t *testing.T) {
	e := &Engine{Dir: "/hub/nano"}
	if got := strings.Join(e.args(), " "); got != "serve /hub/nano" {
		t.Errorf("args = %q", got)
	}
	e.VAD = "/hub/silero"
	if got := strings.Join(e.args(), " "); got != "serve /hub/nano /hub/silero" {
		t.Errorf("args with Silero = %q, want its folder last", got)
	}
}
