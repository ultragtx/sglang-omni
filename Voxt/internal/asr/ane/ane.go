// Package ane recognises speech with Cohere Transcribe 2 on the Apple
// Neural Engine: voxtnew-ane (helper/README.md), fed frames on its standard
// input and answering in JSON lines (helper/Sources/VoxtNewANEKit/ANEWire.swift).
// One process serves every open stream; it starts at the first Open and
// stops once it has had no stream for Engine.Idle.
//
// Imports: asr.
package ane

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/sgl-project/sglang-omni/Voxt/internal/asr"
)

const provider = "ane"

// BinName is the process's executable, beside the helper's.
const BinName = "voxtnew-ane"

// Engine runs voxtnew-ane at Bin on the Core ML models in Dir.
type Engine struct {
	Bin, Dir string
	// Compiled is where a download's .mlpackage models are compiled once
	// (voxtnew-ane's own folder of this app); "": Dir holds them compiled.
	Compiled string
	// Idle is how long the process stays up with no stream; 0: until Close.
	Idle time.Duration
	// Log receives the process's standard error (a stream's stats as it ends).
	Log func(string)

	mu   sync.Mutex
	p    *proc
	stop *time.Timer
}

// Caps: it streams and transcribes files; no prompt or hints.
func (e *Engine) Caps() asr.Caps { return asr.Caps{Stream: true, File: true} }

// Pieces is how the final pass cuts what the streams left: each piece is a
// stream of its own, which commits a sentence at most every 10 s.
func (e *Engine) Pieces(asr.PieceTuning) (asr.Pieces, bool) {
	return asr.Pieces{Min: 20 * time.Second, Max: 45 * time.Second, PauseMin: 300 * time.Millisecond, Window: 100 * time.Millisecond}, true
}

// Start starts the process and waits until its models are loaded: the
// first load after a new build compiles them for the Neural Engine (about a
// minute for 2B); later ones read Core ML's cache in about a second.
func (e *Engine) Start(ctx context.Context) error {
	e.mu.Lock()
	p, err := e.running()
	if err == nil {
		e.idleLocked(p)
	}
	e.mu.Unlock()
	if err != nil {
		return err
	}
	return p.wait(ctx)
}

// Close stops the process; its open streams end with an error.
func (e *Engine) Close() {
	e.mu.Lock()
	p := e.p
	e.p = nil
	e.mu.Unlock()
	if p != nil {
		p.close()
	}
}

// running is the process, started when there is none or it ended (e.mu held).
func (e *Engine) running() (*proc, error) {
	if e.p != nil && e.p.deadErr() == nil {
		return e.p, nil
	}
	p, err := startProc(e.Bin, e.args(), e.Log)
	if err != nil {
		return nil, err
	}
	p.onEmpty = func() { e.idle(p) }
	e.p = p
	return p, nil
}

// idle arms the stop of p after Idle, when it has no stream.
func (e *Engine) idle(p *proc) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.idleLocked(p)
}

func (e *Engine) idleLocked(p *proc) {
	if e.Idle <= 0 || e.p != p || p.open() > 0 {
		return
	}
	if e.stop != nil {
		e.stop.Stop()
	}
	e.stop = time.AfterFunc(e.Idle, func() {
		e.mu.Lock()
		if e.p != p || p.open() > 0 {
			e.mu.Unlock()
			return
		}
		e.p = nil
		e.mu.Unlock()
		p.close()
	})
}

// Open starts a stream; it waits for the models when the process is
// still loading them.
func (e *Engine) Open(ctx context.Context, req asr.StreamRequest) (asr.Stream, error) {
	if req.SampleRate != 0 && req.SampleRate != asr.SampleRate {
		return nil, &asr.Error{Kind: asr.KindConfig, Provider: provider, Detail: fmt.Sprintf("sample rate %d, want %d", req.SampleRate, asr.SampleRate)}
	}
	e.mu.Lock()
	p, err := e.running()
	if err != nil {
		e.mu.Unlock()
		return nil, err
	}
	if e.stop != nil {
		e.stop.Stop()
	}
	st, err := p.openStream(langCode(req.Lang))
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if err := p.wait(ctx); err != nil {
		st.Close()
		return nil, err
	}
	go func() {
		select {
		case <-ctx.Done():
			st.end(asr.Event{Kind: asr.EventError, Err: &asr.Error{Kind: asr.KindCancelled, Provider: provider, Err: ctx.Err()}}, true)
		case <-st.done:
		}
	}()
	return st, nil
}

// langCode is the model's language for a BCP 47 tag ("zh-Hans": "zh").
func langCode(tag string) string {
	code, _, _ := strings.Cut(strings.TrimSpace(tag), "-")
	return strings.ToLower(code)
}

// proc is one voxtnew-ane process and its streams.
type proc struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	ready   chan struct{} // closed once the models are loaded or the process ended
	onEmpty func()        // its last stream ended

	wmu sync.Mutex // one frame at a time on in

	mu      sync.Mutex
	streams map[byte]*stream
	next    byte
	dead    error
}

// args are voxtnew-ane's: serve <Dir> [Compiled].
func (e *Engine) args() []string {
	if e.Compiled == "" {
		return []string{"serve", e.Dir}
	}
	return []string{"serve", e.Dir, e.Compiled}
}

func startProc(bin string, args []string, logf func(string)) (*proc, error) {
	cmd := exec.Command(bin, args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	errOut, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, &asr.Error{Kind: asr.KindConfig, Provider: provider, Detail: "start " + bin, Err: err}
	}
	go func() {
		sc := bufio.NewScanner(errOut)
		for sc.Scan() {
			if logf != nil {
				logf(sc.Text())
			}
		}
	}()
	p := &proc{cmd: cmd, in: in, ready: make(chan struct{}), streams: map[byte]*stream{}}
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 64<<10), 4<<20)
	go p.read(lines)
	return p, nil
}

// wait returns once the models are loaded, or why they will not be.
func (p *proc) wait(ctx context.Context) error {
	select {
	case <-p.ready:
		return p.deadErr()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// close ends the input: the process exits, its open streams unsaid.
func (p *proc) close() {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_ = p.in.Close() // the process may be gone already
}

func (p *proc) open() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.streams)
}

func (p *proc) deadErr() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dead
}

// openStream gives a stream the next free number (1 to 255) and opens it.
func (p *proc) openStream(lang string) (*stream, error) {
	p.mu.Lock()
	if p.dead != nil {
		defer p.mu.Unlock()
		return nil, p.dead
	}
	if len(p.streams) >= 255 {
		p.mu.Unlock()
		return nil, &asr.Error{Kind: asr.KindServer, Provider: provider, Detail: "255 streams open", Retryable: true}
	}
	for {
		p.next++
		if _, used := p.streams[p.next]; p.next != 0 && !used {
			break
		}
	}
	st := &stream{p: p, id: p.next, events: make(chan asr.Event, 64), done: make(chan struct{})}
	p.streams[st.id] = st
	p.mu.Unlock()
	if err := p.write('O', st.id, []byte(lang)); err != nil {
		p.mu.Lock()
		delete(p.streams, st.id) // not forget: the caller holds Engine.mu, which onEmpty takes
		p.mu.Unlock()
		return nil, err
	}
	return st, nil
}

// forget removes st, true if it was open.
func (p *proc) forget(st *stream) bool {
	p.mu.Lock()
	open := p.streams[st.id] == st
	if open {
		delete(p.streams, st.id)
	}
	empty := len(p.streams) == 0 && p.dead == nil
	p.mu.Unlock()
	if open && empty && p.onEmpty != nil {
		p.onEmpty()
	}
	return open
}

func (p *proc) write(op, id byte, payload []byte) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	h := [6]byte{op, id}
	binary.LittleEndian.PutUint32(h[2:], uint32(len(payload)))
	if _, err := p.in.Write(append(h[:], payload...)); err != nil {
		return &asr.Error{Kind: asr.KindServer, Provider: provider, Detail: BinName + " input", Retryable: true, Err: err}
	}
	return nil
}

type message struct {
	Ev     string  `json:"ev"`
	Stream int     `json:"stream"`
	Text   string  `json:"text"`
	Lang   string  `json:"lang"`
	Msg    string  `json:"msg"`
	End    float64 `json:"end"` // a piece's end in seconds of the stream
}

// read hands the process's events to the streams they name; when it
// exits, the open streams end with its error.
func (p *proc) read(lines *bufio.Scanner) {
	isReady := false
	for lines.Scan() {
		var m message
		if json.Unmarshal(lines.Bytes(), &m) != nil {
			continue
		}
		if m.Ev == "ready" {
			if !isReady {
				isReady = true
				close(p.ready)
			}
			continue
		}
		p.mu.Lock()
		st := p.streams[byte(m.Stream)]
		p.mu.Unlock()
		if st == nil {
			continue // an abandoned stream's
		}
		switch m.Ev {
		case "partial":
			st.send(asr.Event{Kind: asr.EventPartial, Text: m.Text})
		case "piece":
			st.send(asr.Event{Kind: asr.EventPiece, Text: m.Text, Result: asr.Result{Text: m.Text, Duration: seconds(m.End)}})
		case "final":
			st.end(asr.Event{Kind: asr.EventFinal, Text: m.Text, Result: asr.Result{Text: m.Text, Lang: m.Lang, Duration: st.sent()}}, false)
		case "error":
			st.end(asr.Event{Kind: asr.EventError, Err: &asr.Error{Kind: asr.KindServer, Provider: provider, Detail: m.Msg}}, false)
		}
	}
	err := p.cmd.Wait()
	dead := &asr.Error{Kind: asr.KindServer, Provider: provider, Detail: BinName + " exited", Retryable: true, Err: err}
	p.mu.Lock()
	p.dead = dead
	left := p.streams
	p.streams = map[byte]*stream{}
	p.mu.Unlock()
	if !isReady {
		close(p.ready)
	}
	for _, st := range left {
		st.end(asr.Event{Kind: asr.EventError, Err: dead}, false)
	}
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
