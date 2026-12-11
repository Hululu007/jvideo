package app

import (
	"os"
	"path/filepath"
	"testing"
)

// Downloads work in 抖音, 红果短剧 and 哔哩哔哩, so their settings show with
// any one of them on, not only with 抖音 (#473, #479), and stay away when
// only modes without downloads are on.
func TestDownloadSettingsReachableFromEveryDownloadMode(t *testing.T) {
	downloadRows := []string{"下载目录", "下载前确认", "下载时保存封面", "下载时保存字幕与弹幕", "弹幕保存格式", "批量转换已有弹幕"}
	for _, tc := range []struct {
		modes string
		want  bool
	}{
		{`["bili"]`, true},
		{`["hongguo"]`, true},
		{`["douyin"]`, true},
		{`["netease","fanqie"]`, false},
	} {
		t.Run(tc.modes, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			file := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(file, []byte(`{"enabledModes":`+tc.modes+`}`), 0o644); err != nil {
				t.Fatal(err)
			}
			a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 8)})
			a.loadSettings(file)
			tt := newTester(a)
			tt.SetSize(1280, 820)
			tt.Frame()
			a.openSettings(settingsChannels)
			tt.Frame()
			tt.Frame()
			for _, row := range downloadRows {
				if got := tt.HasText(row); got != tc.want {
					t.Errorf("%s: row %q shown=%v, want %v", tc.modes, row, got, tc.want)
				}
			}
		})
	}
}
