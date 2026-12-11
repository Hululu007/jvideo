package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"douyin/internal/dy"
)

// #226: beside the video, dragging the comments' left edge widens them and
// narrows the video; the width is kept, and a double click puts back the
// one that follows the window.
func TestCommentsWidthBesideTheVideo(t *testing.T) {
	p := stub("推荐", 3)
	a := withRoots(&app{pages: []*page{p}, settingsFile: filepath.Join(t.TempDir(), "settings.json")})
	tt := newTester(a)
	a.sheet = &sheet{done: true, v: p.list[0].v, items: []dy.Comment{{ID: "a", Author: "网友", Text: "第一条评论"}}}
	settle := func() {
		tt.Frame()
		tt.Advance(videoSheetMotion.Duration)
		tt.Advance(videoSheetMotion.Duration)
	}
	settle()
	panelX := func() float32 {
		t.Helper()
		edge, ok := tt.Access("评论区宽度分隔条")
		if !ok {
			t.Fatalf("no edge to drag beside the video: %q", tt.Texts())
		}
		return edge.Bounds.X
	}
	x0 := panelX()
	if got := 1100 - 16 - x0; got != sideW(1100) {
		t.Fatalf("the comments open %v wide, want sideW's %v", got, sideW(1100))
	}
	tt.Press(x0+4, 300)
	tt.Move(x0-60, 300)
	tt.Move(x0-120, 300)
	tt.Release(x0-120, 300)
	settle()
	if got := 1100 - 16 - panelX(); got < sideW(1100)+100 || a.commentsW != got {
		t.Fatalf("dragged 120 px left: comments %v wide, kept %v", got, a.commentsW)
	}
	if closeBtn, _ := tt.Find("关闭评论"); closeBtn.X+closeBtn.W > 1100-16+1 {
		t.Fatalf("the wider comments run past the page's edge: %+v", closeBtn)
	}
	a.saveSettings()
	b, err := os.ReadFile(a.settingsFile)
	if err != nil || !strings.Contains(string(b), `"commentsWidth"`) {
		t.Fatalf("settings file missing commentsWidth: %s, err=%v", b, err)
	}
	next := &app{}
	next.loadSettings(a.settingsFile)
	if next.commentsW != a.commentsW {
		t.Fatalf("read back width %v, want %v", next.commentsW, a.commentsW)
	}

	x := panelX() + 4
	tt.ClickAt(x, 300)
	tt.ClickAt(x, 300)
	settle()
	if a.commentsW != 0 || 1100-16-panelX() != sideW(1100) {
		t.Fatalf("double click: kept %v, %v wide", a.commentsW, 1100-16-panelX())
	}
}

func TestCommentsWidthInTheaterMode(t *testing.T) {
	p := stub("推荐", 2)
	a := withRoots(&app{pages: []*page{p}, theater: true})
	tt := newTester(a)
	a.sheet = &sheet{done: true, v: p.list[0].v, items: []dy.Comment{{ID: "a", Author: "网友", Text: "网页全屏评论"}}}
	settle := func() {
		tt.Frame()
		tt.Advance(videoSheetMotion.Duration)
		tt.Advance(videoSheetMotion.Duration)
	}
	settle()
	panelX := func() float32 {
		t.Helper()
		edge, ok := tt.Access("评论区宽度分隔条")
		if !ok {
			t.Fatalf("no edge to drag in theater mode: %q", tt.Texts())
		}
		return edge.Bounds.X
	}
	x0 := panelX()
	if got := 1100 - 16 - x0; got != sideW(1100) {
		t.Fatalf("theater comments open %v wide, want %v", got, sideW(1100))
	}
	tt.Press(x0+4, 300)
	tt.Move(x0-90, 300)
	tt.Release(x0-90, 300)
	settle()
	if got := 1100 - 16 - panelX(); got < sideW(1100)+80 || a.commentsW != got {
		t.Fatalf("theater drag left: comments %v wide, kept %v", got, a.commentsW)
	}
	// Drag far right to verify lower clamp at commentsMinW.
	x1 := panelX()
	tt.Press(x1+4, 300)
	tt.Move(x1+400, 300)
	tt.Release(x1+400, 300)
	settle()
	if a.commentsW != commentsMinW || 1100-16-panelX() != commentsMinW {
		t.Fatalf("clamped min width: kept %v, rendered %v, want %v", a.commentsW, 1100-16-panelX(), commentsMinW)
	}
	// Double click restores window-following width.
	x2 := panelX() + 4
	tt.ClickAt(x2, 300)
	tt.ClickAt(x2, 300)
	settle()
	if a.commentsW != 0 || 1100-16-panelX() != sideW(1100) {
		t.Fatalf("theater double click: kept %v, rendered %v", a.commentsW, 1100-16-panelX())
	}
}

func TestCommentsSideWClampingAndSettings(t *testing.T) {
	t.Parallel()
	a := &app{}
	if got := a.commentsSideW(1100, 1100-contentLeft-16); got != sideW(1100) {
		t.Fatalf("default width = %v, want %v", got, sideW(1100))
	}
	a.commentsW = 120
	if got := a.commentsSideW(1600, 1600-contentLeft-16); got != commentsMinW {
		t.Fatalf("below min width = %v, want %v", got, commentsMinW)
	}
	a.commentsW = 900
	if got := a.commentsSideW(1600, 1600-contentLeft-16); got != commentsMaxW {
		t.Fatalf("above max width = %v, want %v", got, commentsMaxW)
	}
	// Keep at least theaterVideoW (360) for the video.
	room := float32(800)
	if got, want := a.commentsSideW(900, room), room-16-theaterVideoW; got != want {
		t.Fatalf("room-clamped width = %v, want %v", got, want)
	}
	// Ultra-narrow portrait window stays within the window instead of overflowing.
	if got, want := a.commentsSideW(280, 264), sideW(280); got != want {
		t.Fatalf("ultra-narrow width = %v, want %v", got, want)
	}

	// Negative persisted width sanitizes to 0, and settings.equal tracks CommentsWidth.
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(`{"commentsWidth":-42}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := &app{}
	loaded.loadSettings(file)
	if loaded.commentsW != 0 {
		t.Fatalf("negative commentsWidth loaded as %v, want 0", loaded.commentsW)
	}
	s1, s2 := defaultSettings, defaultSettings
	s2.CommentsWidth = 480
	if s1.equal(s2) {
		t.Fatal("settings.equal ignored CommentsWidth change")
	}
}

// The comments' edge stays under the pointer: dragged past the widest they go
// and back to where the press began, they are as wide as they were.
func TestCommentsEdgeFollowsThePointerBack(t *testing.T) {
	t.Parallel()
	p := stub("推荐", 3)
	a := withRoots(&app{pages: []*page{p}, settingsFile: filepath.Join(t.TempDir(), "settings.json")})
	tt := newTester(a)
	a.sheet = &sheet{done: true, v: p.list[0].v, items: []dy.Comment{{ID: "a", Author: "网友", Text: "第一条评论"}}}
	settle := func() {
		tt.Frame()
		tt.Advance(videoSheetMotion.Duration)
		tt.Advance(videoSheetMotion.Duration)
	}
	settle()
	edgeX := func() float32 {
		t.Helper()
		edge, ok := tt.Access("评论区宽度分隔条")
		if !ok {
			t.Fatalf("no edge to drag beside the video: %q", tt.Texts())
		}
		return edge.Bounds.X
	}
	x0 := edgeX()
	tt.Press(x0+4, 300)
	for x := x0 + 4; x > x0-600; x -= 50 { // far past the widest the comments go
		tt.Move(x, 300)
	}
	if w := 1100 - 16 - edgeX(); w > commentsMaxW {
		t.Fatalf("the comments went %v wide, past the widest, %v", w, commentsMaxW)
	}
	for x := x0 - 600; x < x0+4; x += 50 {
		tt.Move(x, 300)
	}
	tt.Move(x0+4, 300)
	tt.Release(x0+4, 300)
	settle()
	if got := edgeX(); got < x0-1 || got > x0+1 {
		t.Fatalf("back where the press began, the edge is at %v, want %v", got, x0)
	}
}

