package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"douyin/internal/fq"
	"douyin/internal/fq/tts"
	"douyin/internal/media"
)

const (
	// fqTTSProviderFanqie selects Fanqie Novel's built-in free AI voices
	// (including multi-character emotional voices) streamed over the app API.
	fqTTSProviderFanqie = "fanqie"

	fqNativeAudioResolveTimeout = 20 * time.Second
	fqNativeToneLoadTimeout     = 8 * time.Second
	fqNativePollInterval        = 200 * time.Millisecond
	fqNativeSeekSettleWindow    = 750 * time.Millisecond
)

var (
	fqIconVoice     = strokeIcon(`<path d="M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3Z"/><path d="M19 10v2a7 7 0 0 1-14 0v-2"/><path d="M12 19v3"/>`)
	fqIconCaretDown = strokeIcon(`<path d="m6 9 6 6 6-6"/>`)
	fqIconCheck     = strokeIcon(`<path d="M20 6 9 17l-5-5"/>`)
)

// fqNativeAudioPlayer abstracts *media.Music so chapter-level native TTS tests
// run deterministically without audio hardware.
type fqNativeAudioPlayer interface {
	Play()
	Pause()
	Playing() bool
	Seek(time.Duration)
	SetLoop(bool)
	OnEnd(func())
	Ended() bool
	SetMuted(bool)
	SetVolume(float64)
	SetLoudnessNorm(bool)
	SetSpeed(float64)
	Position() time.Duration
	Duration() time.Duration
	Err() error
	Close()
}

// fqNativeAudioOpener opens a streaming chapter audio URL into an fqNativeAudioPlayer.
type fqNativeAudioOpener func(ctx context.Context, rawURL string, opts media.StreamOptions) (fqNativeAudioPlayer, error)

// fqNormalizeTTSProvider maps empty or unknown values to fqTTSProviderFanqie
// so new installs default to Fanqie's free multi-character emotional voice.
func fqNormalizeTTSProvider(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case tts.ProviderSystem:
		return tts.ProviderSystem
	case tts.ProviderOpenAI:
		return tts.ProviderOpenAI
	default:
		return fqTTSProviderFanqie
	}
}

func (a *app) fqTTSNativeToneValue() string {
	return fq.NormalizeNativeToneID(a.fqTTS.fanqieTone)
}

func (a *app) fqTTSAvailableNativeTones() []fq.NativeTone {
	if len(a.fqTTS.bookTones) > 0 {
		return a.fqTTS.bookTones
	}
	return fq.DefaultNativeTones()
}

func (a *app) fqTTSCurrentNativeTone() fq.NativeTone {
	want := a.fqTTSNativeToneValue()
	tones := a.fqTTSAvailableNativeTones()
	for _, t := range tones {
		if t.ID == want {
			return t
		}
	}
	for _, t := range fq.DefaultNativeTones() {
		if t.ID == want {
			return t
		}
	}
	return fq.NativeTone{ID: want, Title: want}
}

func fqNativeToneDisplayName(t fq.NativeTone) string {
	name := t.DisplayName()
	tr := tl(name)
	if uiEnglish.Load() && hasHan(tr) {
		if t.MultiRole {
			return fmt.Sprintf("Multi-role #%s", t.ID)
		}
		return fmt.Sprintf("Voice #%s", t.ID)
	}
	return tr
}

func fqNativeToneShortTitle(t fq.NativeTone) string {
	title := strings.TrimSpace(t.Title)
	if title == "" {
		return fqNativeToneDisplayName(t)
	}
	tr := tl(title)
	if uiEnglish.Load() && hasHan(tr) {
		return fmt.Sprintf("Voice #%s", t.ID)
	}
	return tr
}

func fqNativeToneDesc(t fq.NativeTone) string {
	desc := strings.TrimSpace(t.Description)
	if desc == "" {
		return ""
	}
	tr := tl(desc)
	if uiEnglish.Load() && hasHan(tr) {
		return ""
	}
	return tr
}

func fqNativeToneFullLabel(t fq.NativeTone) string {
	name := fqNativeToneDisplayName(t)
	desc := fqNativeToneDesc(t)
	if desc == "" {
		return name
	}
	if uiEnglish.Load() {
		return name + " (" + desc + ")"
	}
	return name + "（" + desc + "）"
}

func (a *app) fqTTSEnsureBookTones(f *fqApp, sourceID, bookID string) {
	bookID = strings.TrimSpace(bookID)
	if f == nil || f.svc == nil || bookID == "" {
		return
	}
	if sourceID != "" && sourceID != fq.BuiltinSourceID {
		return
	}
	if a.fqTTS.bookTonesLoading || a.fqTTS.bookTonesID == bookID {
		return
	}
	svc := f.svc
	a.fqTTS.bookTonesLoading = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), fqNativeToneLoadTimeout)
		defer cancel()
		tones, err := svc.BookTones(ctx, bookID)
		a.post(func() {
			a.fqTTS.bookTonesLoading = false
			if err != nil || len(tones) == 0 {
				return
			}
			a.fqTTS.bookTonesID = bookID
			a.fqTTS.bookTones = tones
		})
	}()
}

// fqTTSSetNativeTone updates the selected Fanqie official voice and seamlessly
// switches active playback in place from the current paragraph.
func (a *app) fqTTSSetNativeTone(toneID string) {
	toneID = fq.NormalizeNativeToneID(toneID)
	prev := a.fqTTSNativeToneValue()
	a.fqTTS.fanqieTone = toneID
	a.fqTTS.toneMenuOpen = false
	if a.fq == nil || a.fq.reader.chapter == nil || !a.fq.tts.state.Active {
		return
	}
	if a.fqTTSProviderValue() != fqTTSProviderFanqie {
		return
	}
	if prev == toneID && !a.fq.tts.state.UsingFallback {
		return
	}
	curPara := max(0, a.fq.tts.state.ParaIdx)
	wasPaused := a.fq.tts.state.Paused
	a.fqTTSStartFromReaderWithPause(curPara, wasPaused)
}

// --- Paragraph-proportional timeline for whole-chapter audio streams ---

type fqParaSpan struct {
	paraIdx   int
	speakable bool
	startFrac float64
	endFrac   float64
}

func fqTextSpeechWeight(s string) float64 {
	norm := tts.NormalizeText(s)
	if norm == "" {
		return 0
	}
	w := 2.0 // inter-paragraph pause baseline
	for _, r := range norm {
		switch {
		case unicode.IsSpace(r):
			continue
		case strings.ContainsRune("。！？!?…；;", r):
			w += 1.6
		case strings.ContainsRune("，、：:,—", r):
			w += 0.6
		default:
			w += 1.0
		}
	}
	return w
}

func buildFQParaTimeline(title string, paras []string) []fqParaSpan {
	if len(paras) == 0 {
		return nil
	}
	weights := make([]float64, len(paras))
	total := 0.0
	titleW := fqTextSpeechWeight(title)
	if titleW > 0 {
		total += titleW
	}
	firstSpeakable := -1
	for i, p := range paras {
		w := fqTextSpeechWeight(p)
		weights[i] = w
		if w > 0 {
			if firstSpeakable < 0 {
				firstSpeakable = i
			}
			total += w
		}
	}
	spans := make([]fqParaSpan, len(paras))
	if total <= 0 || firstSpeakable < 0 {
		return spans
	}
	cursor := titleW
	for i, w := range weights {
		if w <= 0 {
			frac := cursor / total
			spans[i] = fqParaSpan{paraIdx: i, speakable: false, startFrac: frac, endFrac: frac}
			continue
		}
		start := cursor / total
		if i == firstSpeakable {
			start = 0 // chapter opening (including spoken title) belongs to first paragraph
		}
		cursor += w
		end := min(1.0, cursor/total)
		spans[i] = fqParaSpan{
			paraIdx:   i,
			speakable: true,
			startFrac: start,
			endFrac:   end,
		}
	}
	return spans
}

func fqSpanSeekTime(spans []fqParaSpan, paraIdx int, dur time.Duration) time.Duration {
	if dur <= 0 || paraIdx <= 0 || paraIdx >= len(spans) {
		return 0
	}
	// If paraIdx is the very first speakable paragraph, play from 0 so the title isn't clipped.
	for i := 0; i < paraIdx; i++ {
		if spans[i].speakable {
			at := time.Duration(spans[paraIdx].startFrac * float64(dur))
			if at < 0 {
				return 0
			}
			if at >= dur {
				return max(0, dur-200*time.Millisecond)
			}
			return at
		}
	}
	return 0
}

func fqParaAtPosition(spans []fqParaSpan, pos, dur time.Duration) int {
	if len(spans) == 0 {
		return -1
	}
	first, last := -1, -1
	for i, sp := range spans {
		if sp.speakable {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return -1
	}
	if dur <= 0 || pos <= 0 {
		return first
	}
	frac := float64(pos) / float64(dur)
	if frac >= 1.0 {
		return last
	}
	cur := first
	for i, sp := range spans {
		if !sp.speakable {
			continue
		}
		if frac >= sp.startFrac {
			cur = i
		} else {
			break
		}
	}
	return cur
}

func fqNextSpeakablePara(paras []string, start int) int {
	if start < 0 {
		start = 0
	}
	for i := start; i < len(paras); i++ {
		if tts.NormalizeText(paras[i]) != "" {
			return i
		}
	}
	return -1
}

func fqPrevSpeakablePara(paras []string, start int) int {
	if start >= len(paras) {
		start = len(paras) - 1
	}
	for i := start; i >= 0; i-- {
		if tts.NormalizeText(paras[i]) != "" {
			return i
		}
	}
	return -1
}

// --- Native chapter-audio session runner ---

type fqNativeTTSOpts struct {
	Svc            *fq.Service
	OpenAudio      func(ctx context.Context, rawURL string, opts media.StreamOptions) (fqNativeAudioPlayer, error)
	FallbackSystem bool
	Speed          float64
	Volume         float64
	Muted          bool
	OnState        func(tts.State)
	OnFallback     func(chapter tts.ChapterInput, paraIdx int, paused bool, reason error)
}

type fqNativeTTS struct {
	mu      sync.Mutex
	opts    fqNativeTTSOpts
	chapter tts.ChapterInput
	toneID  string
	spans   []fqParaSpan
	dur     time.Duration

	gen        uint64
	emitSeq    uint64
	active     bool
	playing    bool
	paused     bool
	loading    bool
	paraIdx    int
	speed      float64
	volume     float64
	muted      bool
	errMsg     string
	seekPara   int
	seekTarget time.Duration
	seekUntil  time.Time

	loadCancel context.CancelFunc
	pollStop   chan struct{}
	player     fqNativeAudioPlayer

	wg          sync.WaitGroup
	emitMu      sync.Mutex
	lastEmitted uint64
}

func newFQNativeTTS(opts fqNativeTTSOpts) *fqNativeTTS {
	return &fqNativeTTS{
		opts:   opts,
		speed:  tts.ClampSpeed(opts.Speed),
		volume: tts.ClampVolume(opts.Volume),
		muted:  opts.Muted,
	}
}

func (n *fqNativeTTS) Reconfigure(opts fqNativeTTSOpts) {
	n.mu.Lock()
	n.opts = opts
	n.speed = tts.ClampSpeed(opts.Speed)
	n.volume = tts.ClampVolume(opts.Volume)
	n.muted = opts.Muted
	p := n.player
	spd, vol, muted := n.speed, n.volume, n.muted
	n.mu.Unlock()

	if p != nil {
		p.SetMuted(muted)
		p.SetVolume(vol)
		p.SetSpeed(spd)
	}
}

func (n *fqNativeTTS) State() tts.State {
	if n == nil {
		return tts.State{}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.snapshotLocked(false)
}

func (n *fqNativeTTS) snapshotLocked(chapterDone bool) tts.State {
	vol := n.volume
	if n.muted {
		vol = 0
	}
	return tts.State{
		Active:      n.active,
		Playing:     n.playing,
		Paused:      n.paused,
		Loading:     n.loading,
		SourceID:    n.chapter.SourceID,
		BookID:      n.chapter.BookID,
		ItemID:      n.chapter.ItemID,
		ParaIdx:     n.paraIdx,
		TotalParas:  len(n.chapter.Paragraphs),
		Speed:       n.speed,
		Volume:      vol,
		ChapterDone: chapterDone,
		ErrMsg:      n.errMsg,
	}
}

func (n *fqNativeTTS) nextEmitLocked(chapterDone bool) (uint64, tts.State, func(tts.State)) {
	n.emitSeq++
	return n.emitSeq, n.snapshotLocked(chapterDone), n.opts.OnState
}

func (n *fqNativeTTS) deliver(seq uint64, st tts.State, cb func(tts.State)) {
	if cb == nil {
		return
	}
	n.emitMu.Lock()
	if seq <= n.lastEmitted {
		n.emitMu.Unlock()
		return
	}
	n.lastEmitted = seq
	cb(st)
	n.emitMu.Unlock()
}

func (n *fqNativeTTS) stopResourcesLocked() fqNativeAudioPlayer {
	if n.loadCancel != nil {
		n.loadCancel()
		n.loadCancel = nil
	}
	if n.pollStop != nil {
		close(n.pollStop)
		n.pollStop = nil
	}
	p := n.player
	n.player = nil
	return p
}

func (n *fqNativeTTS) Start(chapter tts.ChapterInput, toneID string, startPara int, startPaused bool) {
	chapter.Paragraphs = append([]string(nil), chapter.Paragraphs...)
	toneID = fq.NormalizeNativeToneID(toneID)

	n.mu.Lock()
	oldPlayer := n.stopResourcesLocked()
	n.gen++
	myGen := n.gen
	n.chapter = chapter
	n.toneID = toneID
	n.dur = 0
	n.errMsg = ""
	n.seekUntil = time.Time{}

	if len(chapter.Paragraphs) == 0 {
		n.active, n.playing, n.paused, n.loading = false, false, false, false
		n.paraIdx = 0
		n.errMsg = tts.ErrEmptyText.Error()
		seq, st, cb := n.nextEmitLocked(false)
		n.mu.Unlock()
		if oldPlayer != nil {
			oldPlayer.Close()
		}
		n.deliver(seq, st, cb)
		return
	}
	if startPara < 0 {
		startPara = 0
	}
	if startPara >= len(chapter.Paragraphs) {
		startPara = len(chapter.Paragraphs) - 1
	}
	idx := fqNextSpeakablePara(chapter.Paragraphs, startPara)
	if idx < 0 {
		idx = fqPrevSpeakablePara(chapter.Paragraphs, startPara)
	}
	if idx < 0 {
		n.active, n.playing, n.paused, n.loading = false, false, false, false
		n.paraIdx = 0
		n.errMsg = tts.ErrEmptyText.Error()
		seq, st, cb := n.nextEmitLocked(false)
		n.mu.Unlock()
		if oldPlayer != nil {
			oldPlayer.Close()
		}
		n.deliver(seq, st, cb)
		return
	}

	opts := n.opts
	// Custom third-party book sources have no Fanqie official audio stream.
	if chapter.SourceID != "" && chapter.SourceID != fq.BuiltinSourceID {
		if opts.FallbackSystem && opts.OnFallback != nil {
			n.active, n.playing, n.paused, n.loading = false, false, false, false
			n.mu.Unlock()
			if oldPlayer != nil {
				oldPlayer.Close()
			}
			opts.OnFallback(chapter, idx, startPaused, errors.New("custom book source"))
			return
		}
		n.active = true
		n.playing = false
		n.paused = true
		n.loading = false
		n.paraIdx = idx
		n.errMsg = "当前书源非番茄官方书籍，无法使用官方听书音色"
		seq, st, cb := n.nextEmitLocked(false)
		n.mu.Unlock()
		if oldPlayer != nil {
			oldPlayer.Close()
		}
		n.deliver(seq, st, cb)
		return
	}

	n.spans = buildFQParaTimeline(chapter.Title, chapter.Paragraphs)
	n.active = true
	n.playing = false
	n.paused = startPaused
	n.loading = true
	n.paraIdx = idx

	ctx, cancel := context.WithCancel(context.Background())
	n.loadCancel = cancel
	seq, st, cb := n.nextEmitLocked(false)
	n.mu.Unlock()

	if oldPlayer != nil {
		oldPlayer.Close()
	}
	n.deliver(seq, st, cb)

	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		defer cancel()
		n.loadAndPlay(ctx, myGen, opts, chapter, toneID)
	}()
}

func (n *fqNativeTTS) loadAndPlay(ctx context.Context, myGen uint64, opts fqNativeTTSOpts, chapter tts.ChapterInput, toneID string) {
	if opts.Svc == nil {
		n.handleLoadFailure(myGen, errors.New("番茄小说服务未就绪"))
		return
	}
	reqCtx, reqCancel := context.WithTimeout(ctx, fqNativeAudioResolveTimeout)
	stream, err := opts.Svc.ChapterAudio(reqCtx, chapter.BookID, chapter.ItemID, toneID)
	reqCancel()
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		n.handleLoadFailure(myGen, err)
		return
	}

	openFn := opts.OpenAudio
	if openFn == nil {
		openFn = func(c context.Context, rawURL string, sOpts media.StreamOptions) (fqNativeAudioPlayer, error) {
			return media.OpenMusic(c, rawURL, sOpts, 0, 0)
		}
	}
	var fallbacks []string
	if stream.BackupURL != "" {
		fallbacks = []string{stream.BackupURL}
	}
	sOpts := media.StreamOptions{
		DecryptKey:      stream.DecryptKey,
		FallbackSources: fallbacks,
		LoudnessNorm:    loudnessNormNow.Load(),
	}
	ap, err := openFn(ctx, stream.MainURL, sOpts)
	if ctx.Err() != nil {
		if ap != nil {
			ap.Close()
		}
		return
	}
	if err != nil {
		n.handleLoadFailure(myGen, err)
		return
	}

	n.mu.Lock()
	if n.gen != myGen || !n.active {
		n.mu.Unlock()
		ap.Close()
		return
	}
	dur := ap.Duration()
	if dur <= 0 {
		dur = stream.Duration
	}
	n.dur = dur
	n.player = ap
	n.loading = false
	n.errMsg = ""
	paused := n.paused
	n.playing = !paused
	spd, vol, muted := n.speed, n.volume, n.muted
	targetPara := n.paraIdx
	seekAt := fqSpanSeekTime(n.spans, targetPara, dur)
	if seekAt > 0 {
		n.seekPara = targetPara
		n.seekTarget = seekAt
		n.seekUntil = time.Now().Add(fqNativeSeekSettleWindow)
	}
	pollStop := make(chan struct{})
	n.pollStop = pollStop
	seq, st, cb := n.nextEmitLocked(false)
	n.mu.Unlock()

	ap.SetLoop(false)
	ap.SetLoudnessNorm(loudnessNormNow.Load())
	ap.SetMuted(muted)
	ap.SetVolume(vol)
	ap.SetSpeed(spd)
	ap.OnEnd(func() {
		n.handleTrackEnd(myGen)
	})
	if seekAt > 0 {
		ap.Seek(seekAt)
	}
	if !paused {
		ap.Play()
	}

	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		n.pollLoop(myGen, pollStop, ap)
	}()

	n.deliver(seq, st, cb)
}

func (n *fqNativeTTS) handleLoadFailure(myGen uint64, err error) {
	n.mu.Lock()
	if n.gen != myGen || !n.active {
		n.mu.Unlock()
		return
	}
	opts := n.opts
	ch := n.chapter
	paraIdx := n.paraIdx
	paused := n.paused
	if opts.FallbackSystem && opts.OnFallback != nil {
		n.active = false
		n.loading = false
		n.playing = false
		n.mu.Unlock()
		opts.OnFallback(ch, paraIdx, paused, err)
		return
	}
	n.loading = false
	n.playing = false
	n.paused = true
	n.errMsg = err.Error()
	seq, st, cb := n.nextEmitLocked(false)
	n.mu.Unlock()
	n.deliver(seq, st, cb)
}

func (n *fqNativeTTS) pollLoop(myGen uint64, stop <-chan struct{}, ap fqNativeAudioPlayer) {
	ticker := time.NewTicker(fqNativePollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		if err := ap.Err(); err != nil {
			n.handleRuntimeError(myGen, ap, err)
			return
		}
		pos := ap.Position()
		pDur := ap.Duration()

		n.mu.Lock()
		if n.gen != myGen || !n.active || n.player != ap || n.paused {
			n.mu.Unlock()
			continue
		}
		if pDur > 0 {
			n.dur = pDur
		}
		dur := n.dur
		now := time.Now()
		if now.Before(n.seekUntil) {
			diff := pos - n.seekTarget
			if diff < 0 {
				diff = -diff
			}
			if diff > 500*time.Millisecond {
				n.mu.Unlock()
				continue
			}
			n.seekUntil = time.Time{}
		}
		idx := fqParaAtPosition(n.spans, pos, dur)
		if idx < 0 || idx == n.paraIdx {
			n.mu.Unlock()
			continue
		}
		n.paraIdx = idx
		seq, st, cb := n.nextEmitLocked(false)
		n.mu.Unlock()
		n.deliver(seq, st, cb)
	}
}

func (n *fqNativeTTS) handleRuntimeError(myGen uint64, ap fqNativeAudioPlayer, err error) {
	n.mu.Lock()
	if n.gen != myGen || !n.active || n.player != ap {
		n.mu.Unlock()
		return
	}
	oldPlayer := n.stopResourcesLocked()
	opts := n.opts
	ch := n.chapter
	paraIdx := n.paraIdx
	paused := n.paused
	if opts.FallbackSystem && opts.OnFallback != nil {
		n.active = false
		n.playing = false
		n.loading = false
		n.mu.Unlock()
		if oldPlayer != nil {
			oldPlayer.Close()
		}
		opts.OnFallback(ch, paraIdx, paused, err)
		return
	}
	n.playing = false
	n.paused = true
	n.loading = false
	n.errMsg = err.Error()
	seq, st, cb := n.nextEmitLocked(false)
	n.mu.Unlock()
	if oldPlayer != nil {
		oldPlayer.Close()
	}
	n.deliver(seq, st, cb)
}

func (n *fqNativeTTS) handleTrackEnd(myGen uint64) {
	n.mu.Lock()
	if n.gen != myGen || !n.active {
		n.mu.Unlock()
		return
	}
	oldPlayer := n.stopResourcesLocked()
	n.active = false
	n.playing = false
	n.paused = false
	n.loading = false
	seq, st, cb := n.nextEmitLocked(true)
	n.mu.Unlock()

	if oldPlayer != nil {
		oldPlayer.Close()
	}
	n.deliver(seq, st, cb)
}

func (n *fqNativeTTS) Pause() {
	if n == nil {
		return
	}
	n.mu.Lock()
	if !n.active || n.paused {
		n.mu.Unlock()
		return
	}
	n.paused = true
	n.playing = false
	p := n.player
	seq, st, cb := n.nextEmitLocked(false)
	n.mu.Unlock()

	if p != nil {
		p.Pause()
	}
	n.deliver(seq, st, cb)
}

func (n *fqNativeTTS) Resume() {
	if n == nil {
		return
	}
	n.mu.Lock()
	if !n.active || !n.paused {
		n.mu.Unlock()
		return
	}
	if n.player == nil && !n.loading && n.errMsg != "" {
		ch := n.chapter
		tone := n.toneID
		para := n.paraIdx
		n.mu.Unlock()
		n.Start(ch, tone, para, false)
		return
	}
	n.paused = false
	p := n.player
	if p != nil {
		n.playing = true
	}
	seq, st, cb := n.nextEmitLocked(false)
	n.mu.Unlock()

	if p != nil {
		p.Play()
	}
	n.deliver(seq, st, cb)
}

func (n *fqNativeTTS) Toggle() {
	if n == nil {
		return
	}
	n.mu.Lock()
	active, paused := n.active, n.paused
	n.mu.Unlock()
	if !active {
		return
	}
	if paused {
		n.Resume()
	} else {
		n.Pause()
	}
}

func (n *fqNativeTTS) Stop() {
	if n == nil {
		return
	}
	n.mu.Lock()
	wasActive := n.active || n.playing || n.paused || n.loading || n.errMsg != "" || n.player != nil
	oldPlayer := n.stopResourcesLocked()
	n.gen++
	n.active = false
	n.playing = false
	n.paused = false
	n.loading = false
	n.errMsg = ""
	n.seekUntil = time.Time{}
	var seq uint64
	var st tts.State
	var cb func(tts.State)
	if wasActive {
		seq, st, cb = n.nextEmitLocked(false)
	}
	n.mu.Unlock()

	if oldPlayer != nil {
		oldPlayer.Close()
	}
	if wasActive {
		n.deliver(seq, st, cb)
	}
}

func (n *fqNativeTTS) StepParagraph(delta int) {
	if n == nil || delta == 0 {
		return
	}
	n.mu.Lock()
	if !n.active || len(n.chapter.Paragraphs) == 0 {
		n.mu.Unlock()
		return
	}
	target := n.paraIdx
	steps := delta
	if steps > 0 {
		for steps > 0 {
			next := fqNextSpeakablePara(n.chapter.Paragraphs, target+1)
			if next < 0 {
				break
			}
			target = next
			steps--
		}
	} else {
		for steps < 0 {
			prev := fqPrevSpeakablePara(n.chapter.Paragraphs, target-1)
			if prev < 0 {
				break
			}
			target = prev
			steps++
		}
	}
	if target == n.paraIdx && n.errMsg == "" {
		n.mu.Unlock()
		return
	}
	n.paraIdx = target
	p := n.player
	paused := n.paused
	var seekAt time.Duration
	hasSeek := false
	if p != nil {
		if d := p.Duration(); d > 0 {
			n.dur = d
		}
		seekAt = fqSpanSeekTime(n.spans, target, n.dur)
		hasSeek = n.dur > 0
		if hasSeek {
			n.seekPara = target
			n.seekTarget = seekAt
			n.seekUntil = time.Now().Add(fqNativeSeekSettleWindow)
		}
	}
	seq, st, cb := n.nextEmitLocked(false)
	n.mu.Unlock()

	if p != nil && hasSeek {
		p.Seek(seekAt)
		if !paused && !p.Playing() {
			p.Play()
		}
	}
	n.deliver(seq, st, cb)
}

func (n *fqNativeTTS) SetSpeed(speed float64) float64 {
	s := tts.ClampSpeed(speed)
	if n == nil {
		return s
	}
	n.mu.Lock()
	changed := n.speed != s
	n.speed = s
	p := n.player
	active := n.active
	var seq uint64
	var st tts.State
	var cb func(tts.State)
	if changed && active {
		seq, st, cb = n.nextEmitLocked(false)
	}
	n.mu.Unlock()

	if p != nil {
		p.SetSpeed(s)
	}
	if changed && active {
		n.deliver(seq, st, cb)
	}
	return s
}

func (n *fqNativeTTS) SetVolume(vol float64, muted bool) {
	if n == nil {
		return
	}
	v := tts.ClampVolume(vol)
	n.mu.Lock()
	n.volume = v
	n.muted = muted
	p := n.player
	n.mu.Unlock()
	if p != nil {
		p.SetMuted(muted)
		p.SetVolume(v)
	}
}

func (n *fqNativeTTS) Wait() {
	if n != nil {
		n.wg.Wait()
	}
}

// --- App-level glue for native Fanqie TTS + system fallback ---

func (a *app) fqNativeTTSOptions(f *fqApp) fqNativeTTSOpts {
	vol := 1.0
	if a.volume > 0 {
		vol = tts.ClampVolume(a.volume)
	}
	var svc *fq.Service
	if f != nil {
		svc = f.svc
	}
	return fqNativeTTSOpts{
		Svc:            svc,
		OpenAudio:      a.fqTTS.openNativeAudio,
		FallbackSystem: a.fqTTSFallbackEnabled(),
		Speed:          a.fqTTSSpeedValue(),
		Volume:         vol,
		Muted:          a.muted,
		OnState: func(st tts.State) {
			a.post(func() {
				a.fqTTSHandleState(f, st)
			})
		},
		OnFallback: func(ch tts.ChapterInput, paraIdx int, paused bool, _ error) {
			a.post(func() {
				a.fqTTSFallbackFromNative(f, ch, paraIdx, paused)
			})
		},
	}
}

func (a *app) fqTTSEnsureNative(f *fqApp) *fqNativeTTS {
	opts := a.fqNativeTTSOptions(f)
	if f.tts.native == nil {
		f.tts.native = newFQNativeTTS(opts)
	} else {
		f.tts.native.Reconfigure(opts)
	}
	return f.tts.native
}

func (a *app) fqTTSFallbackFromNative(f *fqApp, ch tts.ChapterInput, paraIdx int, paused bool) {
	if a.fq != f {
		return
	}
	vol := 1.0
	if a.volume > 0 {
		vol = tts.ClampVolume(a.volume)
	}
	if a.muted {
		vol = 0
	}
	sysVoice := strings.TrimSpace(a.fqTTS.systemVoice)
	sysProv := a.fqTTSBuildProvider(tts.ProviderSystem)
	var announced bool
	opts := tts.EngineOptions{
		Primary:        sysProv,
		FallbackSystem: false,
		Voice:          sysVoice,
		Format:         tts.FormatWAV,
		Cache:          a.fqTTSEnsureCache(f),
		NewPlayer:      a.fqTTS.newPlayer,
		Speed:          a.fqTTSSpeedValue(),
		Volume:         vol,
		OnState: func(st tts.State) {
			st.UsingFallback = true
			if !announced && st.Active {
				announced = true
				st.FallbackNotice = true
			}
			a.post(func() {
				a.fqTTSHandleState(f, st)
			})
		},
	}
	if f.tts.engine == nil {
		f.tts.engine = tts.NewEngine(opts)
	} else {
		f.tts.engine.Reconfigure(opts)
	}
	f.tts.engine.Start(ch, paraIdx)
	if paused {
		f.tts.engine.Pause()
	}
}

func (a *app) fqTTSStartFromReaderWithPause(startPara int, startPaused bool) {
	f := a.fq
	if f == nil || f.reader.chapter == nil {
		a.toast = "暂无可朗读的正文"
		return
	}
	rd := &f.reader
	ch := rd.chapter
	if ch.Locked {
		a.toast = "当前章节未解锁，无法听书"
		return
	}
	if !fqTTSHasSpeakable(ch.Paragraphs) {
		a.toast = "暂无可朗读的正文"
		return
	}
	prov := a.fqTTSProviderValue()
	if prov == tts.ProviderOpenAI && strings.TrimSpace(a.fqTTS.openAIBaseURL) == "" && !a.fqTTSFallbackEnabled() {
		a.toast = "请先在设置中填写自定义 TTS 接口地址"
		return
	}

	begin := func() {
		if a.fq != f || f.reader.chapter != ch {
			return
		}
		f.tts.autoStartSource = ""
		f.tts.autoStartBook = ""
		f.tts.autoStartItem = ""
		f.tts.lastFollowedKey = ""
		f.tts.lastFollowedPara = -1
		input := tts.ChapterInput{
			SourceID:   rd.sourceID,
			BookID:     rd.bookID,
			BookName:   ch.BookName,
			ItemID:     rd.itemID,
			Title:      ch.Title,
			Order:      rd.order,
			Paragraphs: ch.Paragraphs,
		}
		if a.fqTTSProviderValue() == fqTTSProviderFanqie {
			if f.tts.engine != nil {
				f.tts.engine.Stop()
			}
			a.fqTTSEnsureBookTones(f, rd.sourceID, rd.bookID)
			nat := a.fqTTSEnsureNative(f)
			nat.Start(input, a.fqTTSNativeToneValue(), startPara, startPaused)
			return
		}
		if f.tts.native != nil {
			f.tts.native.Stop()
		}
		eng := a.fqTTSEnsureEngine(f)
		eng.Start(input, startPara)
		if startPaused {
			eng.Pause()
		}
	}

	if prov == tts.ProviderOpenAI && !a.fqTTS.keyLoaded {
		a.fqTTSEnsureKeyLoaded(begin)
		return
	}
	begin()
}

func (a *app) fqTTSActiveState() (active, paused bool) {
	if a.fq == nil {
		return false, false
	}
	if a.fq.tts.native != nil {
		if st := a.fq.tts.native.State(); st.Active {
			return true, st.Paused
		}
	}
	if a.fq.tts.engine != nil {
		if st := a.fq.tts.engine.State(); st.Active {
			return true, st.Paused
		}
	}
	return false, false
}

// --- Floating tone selector pill & popover above the reader TTS bar ---

func (a *app) fqTTSTonePill(c *ui.Context, rp fqReaderPalette) {
	if a.fqTTSProviderValue() != fqTTSProviderFanqie {
		return
	}
	tone := a.fqTTSCurrentNativeTone()
	label := fqNativeToneDisplayName(tone)
	open := a.fqTTS.toneMenuOpen
	bg := onOff(open, rp.accent.Alpha(0.16), rp.chrome)
	borderCol := onOff(open, rp.accent.Alpha(0.45), rp.hairline)

	btn := ui.ButtonBase(c.Key("fq-tts-tone-btn")).Height(22).MaxWidth(148).PaddingX(7).Radius(11).
		FocusRing(false).Border(1, borderCol).Background(bg).
		Label(tl("切换听书音色")).Tooltip(tl("切换听书音色"))
	if btn.Hovered() && !open {
		btn.Background(rp.hover)
	}
	btn.Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Icon(c, fqIconVoice).Size(11, 11).TextColor(rp.accent).Shrink(0)
			rawText(c, label).FontSize(11).FontWeight(600).TextColor(rp.strong).SingleLine().Shrink(1).MinWidth(0)
			ui.Icon(c, fqIconCaretDown).Size(10, 10).TextColor(rp.muted).Shrink(0)
		})
	})
	if btn.Clicked() {
		a.fqTTS.toneMenuOpen = !a.fqTTS.toneMenuOpen
	}
}

func (a *app) fqTTSTonePopover(c *ui.Context, rp fqReaderPalette, leftX, barW float32, stacked bool) {
	if !a.fqTTS.toneMenuOpen || a.fqTTSProviderValue() != fqTTSProviderFanqie {
		return
	}
	scrim := ui.ButtonBase(c.Key("fq-tts-tone-scrim")).Absolute().Top(0).Left(0).Right(0).Bottom(0).ZIndex(31).
		FocusRing(false).Label(tl("收起音色列表"))
	if scrim.Clicked() {
		a.fqTTS.toneMenuOpen = false
	}

	menuW := min(barW, float32(288))
	bottomY := float32(62)
	if stacked {
		bottomY = 96
	}
	tones := a.fqTTSAvailableNativeTones()
	curID := a.fqTTSNativeToneValue()

	card := ui.Column(c.Key("fq-tts-tone-menu")).Absolute().Bottom(bottomY).Left(leftX).Width(menuW).
		Padding(6).Gap(4).Radius(13).ZIndex(32).
		Background(rp.popover).Border(1, rp.accent.Alpha(0.28)).Shadow(0, 12, 30, -6, rp.shadow)
	card.Children(func() {
		ui.Row(c.Key("fq-tts-tone-hdr")).FillWidth().Padding(4, 8, 2, 8).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl("番茄官方音色")).FontSize(11.5).FontWeight(700).TextColor(rp.muted).SingleLine()
			ui.Text(c, tl("免费")).FontSize(10.5).FontWeight(600).TextColor(rp.accent).SingleLine()
		})
		ui.Scroll(c.Key("fq-tts-tone-list")).FillWidth().MaxHeight(264).TrackScroll(&a.fqTTS.toneMenuScroll).Gap(2).Children(func() {
			for _, t := range tones {
				tone := t
				selected := tone.ID == curID
				item := ui.ButtonBase(c.Key("fq-tts-tone-opt:" + tone.ID)).FillWidth().Height(32).PaddingX(8).Radius(8).
					FocusRing(false).Label(rawStr(fqNativeToneFullLabel(tone)))
				if selected {
					item.Background(rp.accent.Alpha(0.14))
				} else if item.Hovered() {
					item.Background(rp.hover)
				}
				item.Children(func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(14, 14).Center().Shrink(0).Children(func() {
							if selected {
								ui.Icon(c, fqIconCheck).Size(13, 13).TextColor(rp.accent)
							}
						})
						rawText(c, fqNativeToneShortTitle(tone)).FontSize(12.5).
							FontWeight(onOff(selected, 600, 500)).
							TextColor(onOff(selected, rp.accent, rp.strong)).SingleLine().Shrink(1).MinWidth(0)
						if tone.MultiRole {
							ui.Row(c).Height(17).PaddingX(5).Radius(4).AlignItems(ui.Center).
								Background(rp.accent.Alpha(0.15)).Shrink(0).Children(func() {
								ui.Text(c, tl("多角色")).FontSize(10).FontWeight(600).TextColor(rp.accent).SingleLine()
							})
						}
						ui.Box(c).Grow(1)
						if desc := fqNativeToneDesc(tone); desc != "" {
							rawText(c, desc).FontSize(11).TextColor(rp.muted).SingleLine().Shrink(0)
						}
					})
				})
				if item.Clicked() {
					a.fqTTSSetNativeTone(tone.ID)
				}
			}
		})
	})
}

func (a *app) fqTTSNativeToneSettingsRow(c *ui.Context, row func(string, string, func())) {
	tones := a.fqTTSAvailableNativeTones()
	curID := a.fqTTSNativeToneValue()
	opts := make([]string, 0, len(tones)+1)
	ids := make([]string, 0, len(tones)+1)
	selected := ""
	for _, t := range tones {
		lbl := fqNativeToneFullLabel(t)
		opts = append(opts, lbl)
		ids = append(ids, t.ID)
		if t.ID == curID {
			selected = lbl
		}
	}
	if selected == "" {
		fallbackLbl := fqNativeToneDisplayName(fq.NativeTone{ID: curID, Title: curID})
		opts = append(opts, fallbackLbl)
		ids = append(ids, curID)
		selected = fallbackLbl
	}
	row("番茄官方音色", "默认「多角色 · 升级版」自动区分旁白与人物情绪；无需登录免费收听", func() {
		if trSelect(c.Key("fq-tts-native-tone-sel"), &selected, opts).Width(236).Label(tl("番茄官方音色")).Changed() {
			if idx := slices.Index(opts, selected); idx >= 0 {
				a.fqTTSSetNativeTone(ids[idx])
			}
		}
	})
}
