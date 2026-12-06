//go:build windows

package app

import (
	"testing"

	"douyin/internal/dy"
)

func TestWindowsCaptionButtonsKeepTopRightClear(t *testing.T) {
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, c: &dy.Client{}})
	tt := newTester(a)
	for _, name := range []string{"切换深色主题", "窗口置顶", "登录", "设置"} {
		box, ok := tt.Find(name)
		if !ok {
			t.Fatalf("missing %s", name)
		}
		if box.X+box.W > 1100-138 {
			t.Fatalf("%s overlaps caption buttons: %+v", name, box)
		}
	}
}
