package version

import "testing"

func TestCurrentSaysWhatWasStamped(t *testing.T) {
	tag, commit := Tag, Commit
	t.Cleanup(func() { Tag, Commit = tag, commit })
	for _, tc := range []struct {
		tag, commit string
		want        Info
	}{
		{"v1.2.3", "", Info{Version: "v1.2.3", Release: true}},
		{"v1.2.3", "0123abc", Info{Version: "v1.2.3", Release: true}},
		{"", "0123abc", Info{Version: "dev (0123abc)", Commit: "0123abc"}},
		{"", "0123abc-dirty", Info{Version: "dev (0123abc-dirty)", Commit: "0123abc-dirty"}},
		// Not a release tag: never shown as one.
		{"v1.2", "0123abc", Info{Version: "dev (0123abc)", Commit: "0123abc"}},
		{"1.2.3", "0123abc", Info{Version: "dev (0123abc)", Commit: "0123abc"}},
		{"v1.2.3-rc1", "0123abc", Info{Version: "dev (0123abc)", Commit: "0123abc"}},
	} {
		Tag, Commit = tc.tag, tc.commit
		if got := Current(); got != tc.want {
			t.Errorf("Tag %q Commit %q: %+v, want %+v", tc.tag, tc.commit, got, tc.want)
		}
	}
	// A commit that is not one falls back to what Go recorded, which in a
	// test binary is nothing: "unknown", never the stamped text.
	Tag, Commit = "", "abc; rm -rf /"
	if got := Current(); got.Release || got.Version == "dev (abc; rm -rf /)" {
		t.Fatalf("an odd commit was shown: %+v", got)
	}
}

func TestCompareOrdersReleaseTagsAsNumbers(t *testing.T) {
	for _, tc := range []struct {
		a, b  string
		order int
		ok    bool
	}{
		{"v0.1.0", "v0.2.0", -1, true},
		{"v0.10.0", "v0.9.9", 1, true},
		{"v1.0.0", "v1.0.0", 0, true},
		{"v2.0.0", "v10.0.0", -1, true},
		{"v1.0.10", "v1.0.9", 1, true},
		{"dev (0123abc)", "v1.0.0", 0, false},
		{"v1.0.0", "v1.0.0-rc1", 0, false},
		{"", "v1.0.0", 0, false},
	} {
		order, ok := Compare(tc.a, tc.b)
		if order != tc.order || ok != tc.ok {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d, %v", tc.a, tc.b, order, ok, tc.order, tc.ok)
		}
	}
}
