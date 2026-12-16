package app

import "testing"

func TestSettingsGitHubHome(t *testing.T) {
	var opened string
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, settingsOpen: true, settingsWasOpen: true, settingsPage: settingsGeneral, openExternalURL: func(url string) error { opened = url; return nil }})
	tt := newTester(a)
	tt.Frame()
	clickScrolled(t, tt, tl("GitHub 主页"))
	tt.Frame()
	if opened != "https://github.com/deepfry666/jvideo" {
		t.Fatalf("opened %q", opened)
	}
}
