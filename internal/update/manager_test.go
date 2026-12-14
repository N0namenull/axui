package update

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type releaseTransport func(*http.Request) (*http.Response, error)

func (f releaseTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixtureManager(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	metadata := filepath.Join(dir, "release")
	if err := os.WriteFile(metadata, []byte("current v0.4.0\nprevious v0.3.0\nvariant micro\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return &Manager{metadata: metadata, dir: dir, log: slog.Default(), arch: "arm64"}
}

func TestScheduledInstallRefreshesReleaseAndPersistsAttempt(t *testing.T) {
	m := fixtureManager(t)
	now := time.Date(2026, 11, 7, 4, 30, 0, 0, time.Local)
	var checks, starts int
	m.client = &http.Client{Transport: releaseTransport(func(r *http.Request) (*http.Response, error) {
		checks++
		if r.URL.String() != latestReleaseURL {
			t.Fatalf("unexpected release source: %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
			`{"tag_name":"v0.5.0","assets":[{"name":"axui-micro-linux-arm64","state":"uploaded"},` +
				`{"name":"S99axui","state":"uploaded"},{"name":"install.sh","state":"uploaded"},{"name":"SHA256SUMS","state":"uploaded"}]}`))}, nil
	})}
	m.start = func(current installState, target releaseIdentity) error {
		starts++
		if current.Current != "v0.4.0" || target != (releaseIdentity{tag: "v0.5.0"}) {
			t.Fatalf("unexpected scheduled transition: %+v to %+v", current, target)
		}
		return nil
	}
	if p := m.Status().Preferences; p.Enabled || p.Time != defaultTime {
		t.Fatalf("unsafe defaults: %+v", p)
	}
	if err := m.SetPreferences(Preferences{Enabled: true, Time: "4:30"}); !errors.Is(err, ErrPreferences) {
		t.Fatalf("accepted invalid time: %v", err)
	}
	if err := m.SetPreferences(Preferences{Enabled: true, Time: "04:30"}); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{now.Add(-time.Minute), now, now.Add(30 * time.Second)} {
		m.scheduled(context.Background(), func() time.Time { return at })
	}
	if checks != 1 || starts != 1 {
		t.Fatalf("checks=%d starts=%d, want one each", checks, starts)
	}
	if status := m.Status(); !status.Available || status.Latest != "v0.5.0" || status.CheckFailed {
		t.Fatalf("wrong availability: %+v", status)
	}
	if s, err := m.settings(); err != nil || s.AttemptDate != now.Format(time.DateOnly) {
		t.Fatalf("attempt was not persisted: %+v, %v", s, err)
	}
}

func TestScheduledInstallDoesNotStartAfterMinute(t *testing.T) {
	m := fixtureManager(t)
	now := time.Date(2026, 11, 7, 4, 30, 55, 0, time.Local)
	if err := m.SetPreferences(Preferences{Enabled: true, Time: "04:30"}); err != nil {
		t.Fatal(err)
	}
	m.client = &http.Client{Transport: releaseTransport(func(_ *http.Request) (*http.Response, error) {
		now = now.Add(10 * time.Second)
		body := releaseAssetBody("v0.5.0", "axui-linux-arm64", "SHA256SUMS", "S99axui", "install.sh")
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	m.start = func(installState, releaseIdentity) error {
		t.Fatal("launch after the scheduled minute")
		return nil
	}
	if m.scheduled(context.Background(), func() time.Time { return now }) {
		t.Fatal("requested a retry outside the scheduled minute")
	}
	if s, err := m.settings(); err != nil || s.AttemptDate != "" {
		t.Fatalf("skipped attempt was persisted: %+v, %v", s, err)
	}
}

func TestRollbackDisablesAutoInstallOnlyWhenAccepted(t *testing.T) {
	m := fixtureManager(t)
	prefs := Preferences{Enabled: true, Time: "04:30"}
	if err := m.SetPreferences(prefs); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("v0.2.0", true); !errors.Is(err, ErrTarget) {
		t.Fatalf("accepted a stale rollback target: %v", err)
	}
	m.start = func(installState, releaseIdentity) error { return ErrBusy }
	if err := m.Start("v0.3.0", true); !errors.Is(err, ErrBusy) {
		t.Fatalf("expected busy: %v", err)
	}
	if m.Status().Preferences != prefs {
		t.Fatal("failed launch changed preferences")
	}
	m.start = func(current installState, target releaseIdentity) error {
		if current.Current != "v0.4.0" || target != (releaseIdentity{tag: "v0.3.0"}) {
			t.Fatalf("unexpected rollback: %+v to %+v", current, target)
		}
		return nil
	}
	if err := m.Start("v0.3.0", true); err != nil {
		t.Fatal(err)
	}
	if m.Status().Preferences.Enabled {
		t.Fatal("rollback left automatic installation enabled")
	}
}

func TestSchedulerStopsWhenServiceStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := &Manager{metadata: filepath.Join(t.TempDir(), "missing")}
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("update scheduler outlived its service")
	}
}

func TestSchedulerRetriesBusyAfterStartupCheckCrossesMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := fixtureManager(t)
		time.Sleep(55 * time.Second)
		dueAt := time.Now().Truncate(time.Minute).Add(time.Minute)
		if err := m.SetPreferences(Preferences{Enabled: true, Time: dueAt.Format("15:04")}); err != nil {
			t.Fatal(err)
		}
		m.client = &http.Client{Transport: releaseTransport(func(_ *http.Request) (*http.Response, error) {
			time.Sleep(10 * time.Second)
			body := releaseAssetBody("v0.5.0", "axui-micro-linux-arm64", "SHA256SUMS", "S99axui", "install.sh")
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		var starts int
		m.start = func(installState, releaseIdentity) error {
			if time.Now().Truncate(time.Minute) != dueAt {
				t.Fatalf("launch outside the scheduled minute: %v", time.Now())
			}
			starts++
			if starts == 1 {
				return ErrBusy
			}
			cancel()
			return nil
		}
		m.Run(ctx)
		if starts != 2 {
			t.Fatalf("got %d launches, want a retry in the scheduled minute", starts)
		}
		if s, err := m.settings(); err != nil || s.AttemptDate != dueAt.Format(time.DateOnly) {
			t.Fatalf("attempt was not persisted: %+v, %v", s, err)
		}
	})
}

func TestReleaseCheckRejectsMalformedAndIncompleteResponses(t *testing.T) {
	for _, body := range []string{"{", `{"tag_name":"v0.5.0","assets":[]}`, `{"tag_name":"v0.5.0","draft":true}`} {
		if _, err := decodeRelease(strings.NewReader(body), "arm64", "entware"); err == nil {
			t.Errorf("accepted unavailable release response %q", body)
		}
	}
}

func TestReleaseMustBeStableAndComplete(t *testing.T) {
	assets := []string{"axui-micro-linux-arm64", "install.sh", "S99axui", "SHA256SUMS"}
	if !releaseReady("v0.4.0", assets, "arm64", "entware") {
		t.Fatal("complete stable release was rejected")
	}
	if releaseReady("v0.4.0-rc.1", assets, "arm64", "entware") ||
		releaseReady("v0.4.0", assets[:3], "arm64", "entware") ||
		releaseReady("v0.4.0", assets, "arm64", "openwrt") {
		t.Fatal("pre-release, incomplete release, or native-incomplete release accepted")
	}
	if !newer("v0.10.0", "v0.9.9") || newer("v0.3.0", "v0.3.0") || newer("v0.3.0", "v0.4.0") {
		t.Fatal("release ordering is incorrect")
	}
	if newer("v0.5.0-rc.1", "v0.4.0") || newer("v0.5.0", "v0.4.0-rc.1") {
		t.Fatal("an unstable version entered the update comparison")
	}
}

func TestScheduleUsesLocalMinuteAndOnlyOneAttempt(t *testing.T) {
	now := time.Date(2026, 11, 7, 4, 30, 12, 0, time.FixedZone("router", 3*3600))
	prefs := Preferences{Enabled: true, Time: "04:30"}
	if !due(prefs, "", now) || due(prefs, "2026-11-07", now) || due(prefs, "", now.Add(time.Minute)) ||
		due(Preferences{Time: "04:30"}, "", now) {
		t.Fatal("schedule ignored the local minute, previous attempt, or disabled setting")
	}
}

func TestParseInstallMetadata(t *testing.T) {
	state := readInstall(strings.NewReader("current v0.4.0\nprevious v0.3.0\nvariant micro\n"))
	if state.Current != "v0.4.0" || state.Previous != "v0.3.0" {
		t.Fatalf("unexpected install state: %+v", state)
	}
	if state := readInstall(strings.NewReader("current ../../unsafe\nvariant micro\n")); state.Current != "" {
		t.Fatal("accepted invalid installed tag")
	}
	for _, history := range []string{
		"previous \n",
		"previous ../../unsafe\n",
		"previous v0.4.0\n",
		"previous v0.4.0\nvariant full\n",
	} {
		state := readInstall(strings.NewReader("current v0.4.0\nvariant micro\n" + history))
		if state.Current != "v0.4.0" || state.Previous != "" {
			t.Fatalf("invalid or same-tag rollback identity: %+v", state)
		}
	}
}

// Legacy records still carry a variant field. The updater tolerates them for
// loading but never interprets them: full/lite/micro all describe the single
// supported build, so the previous tag remains a valid same-lineage rollback.
func TestParseInstallMetadataToleratesLegacyVariantFields(t *testing.T) {
	for _, variant := range []string{"full", "lite", "micro", "unknown", ""} {
		state := readInstall(strings.NewReader("current v0.4.0\nprevious v0.3.0\nvariant " + variant + "\nprevious_variant full\n"))
		if state.Current != "v0.4.0" || state.Previous != "v0.3.0" {
			t.Fatalf("legacy variant %q changed install state: %+v", variant, state)
		}
	}
}

// Retired variant payloads must never be offered: only the single asset name
// counts as the supported build.
func TestReleaseReadyRejectsRetiredVariantAssets(t *testing.T) {
	for _, arch := range []string{"amd64", "386", "armv5", "arm64", "mipsle", "mipsbe"} {
		if !releaseReady("v0.4.0", []string{"axui-micro-linux-" + arch, "SHA256SUMS", "axui.openwrt"}, arch, "openwrt") {
			t.Fatalf("supported asset selection failed for %s", arch)
		}
		for _, name := range []string{"axui-linux-" + arch, "axui-lite-linux-" + arch} {
			if releaseReady("v0.4.0", []string{name, "SHA256SUMS", "axui.openwrt"}, arch, "openwrt") {
				t.Fatalf("retired variant asset %s was accepted for %s", name, arch)
			}
		}
	}
}

func TestNativeReleaseDecodeRequiresOpenWrtAsset(t *testing.T) {
	for _, arch := range []string{"amd64", "386", "armv5", "arm64", "mipsle", "mipsbe"} {
		entware := []string{"axui-micro-linux-" + arch, "install.sh", "S99axui", "SHA256SUMS"}
		if !releaseReady("v0.4.0", entware, arch, "entware") {
			t.Fatalf("complete Entware %s release was rejected", arch)
		}
		if releaseReady("v0.4.0", entware, arch, "openwrt") {
			t.Fatalf("native %s release without axui.openwrt was accepted", arch)
		}
		native := []string{"axui-micro-linux-" + arch, "SHA256SUMS", "axui.openwrt"}
		if !releaseReady("v0.4.0", native, arch, "openwrt") {
			t.Fatalf("complete native %s release was rejected", arch)
		}
		if releaseReady("v0.4.0", native, arch, "entware") {
			t.Fatalf("Entware accepted a %s release without S99axui and install.sh", arch)
		}
	}
	if releaseReady("v0.4.0", []string{"axui-micro-linux-arm", "SHA256SUMS", "axui.openwrt"}, "armv5", "openwrt") ||
		releaseReady("v0.4.0", []string{"axui-micro-linux-mips", "SHA256SUMS", "axui.openwrt"}, "mipsbe", "openwrt") ||
		releaseReady("v0.4.0", []string{"axui-micro-linux-amd64", "SHA256SUMS", "axui.openwrt", "trusttunnel"}, "amd64", "debian") {
		t.Fatal("unmapped suffix, helper asset, or unknown platform was treated as a complete release")
	}

	entwareBody := releaseAssetBody("v0.5.0", "axui-micro-linux-amd64", "S99axui", "install.sh", "SHA256SUMS")
	if tag, err := decodeRelease(strings.NewReader(entwareBody), "amd64", "entware"); err != nil || tag != "v0.5.0" {
		t.Fatalf("Entware release rejected: %v %s", err, tag)
	}
	if _, err := decodeRelease(strings.NewReader(entwareBody), "amd64", "openwrt"); err == nil {
		t.Fatal("decoded a native release without axui.openwrt")
	}
	pending := `{"tag_name":"v0.5.0","assets":[{"name":"axui-micro-linux-amd64","state":"uploaded"},{"name":"SHA256SUMS","state":"uploaded"},{"name":"axui.openwrt","state":"starter"}]}`
	if _, err := decodeRelease(strings.NewReader(pending), "amd64", "openwrt"); err == nil {
		t.Fatal("pending axui.openwrt asset was treated as uploaded")
	}
	nativeBody := releaseAssetBody("v0.5.0", "axui-micro-linux-mipsbe", "SHA256SUMS", "axui.openwrt")
	if tag, err := decodeRelease(strings.NewReader(nativeBody), "mipsbe", "openwrt"); err != nil || tag != "v0.5.0" {
		t.Fatalf("complete native release rejected: %v %s", err, tag)
	}
	if _, err := decodeRelease(strings.NewReader(nativeBody), "mipsbe", "entware"); err == nil {
		t.Fatal("Entware accepted a release without S99axui and install.sh")
	}
}

func TestEntwareStatusStillAdvertisesRecordedRollback(t *testing.T) {
	m := fixtureManager(t)
	m.platform = "entware"
	if m.Status().Previous != "v0.3.0" {
		t.Fatal("Entware hid a recorded rollback")
	}
}

func TestNativeRollbackNotAdvertisedWithoutProcdAsset(t *testing.T) {
	const previousTag = "v0.3.0"
	const previousURL = "https://api.github.com/repos/n0namenull/axui/releases/tags/" + previousTag
	latest := releaseAssetBody("v0.5.0", "axui-micro-linux-arm64", "SHA256SUMS", "axui.openwrt")
	for _, tc := range []struct {
		name, body string
		code       int
		ready      bool
	}{
		{"no procd asset", releaseAssetBody(previousTag, "axui-micro-linux-arm64", "install.sh", "S99axui", "SHA256SUMS"), http.StatusOK, false},
		{"missing release", "", http.StatusNotFound, false},
		{"complete release", releaseAssetBody(previousTag, "axui-micro-linux-arm64", "SHA256SUMS", "axui.openwrt"), http.StatusOK, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := fixtureManager(t)
			m.platform = "openwrt"
			prefs := Preferences{Enabled: true, Time: "04:30"}
			if err := m.SetPreferences(prefs); err != nil {
				t.Fatal(err)
			}
			starts := 0
			m.start = func(_ installState, target releaseIdentity) error {
				starts++
				if target != (releaseIdentity{tag: previousTag}) {
					t.Fatalf("unexpected rollback target: %+v", target)
				}
				return nil
			}
			assertRejected := func() {
				t.Helper()
				if err := m.Start(previousTag, true); !errors.Is(err, ErrTarget) {
					t.Fatalf("native rollback was not rejected: %v", err)
				}
				if s := m.Status(); s.Previous != "" || s.Preferences != prefs || starts != 0 {
					t.Fatalf("unavailable rollback advertised or changed state: %+v, starts=%d", s, starts)
				}
			}
			assertRejected()
			m.client = &http.Client{Transport: releaseTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case latestReleaseURL:
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(latest))}, nil
				case previousURL:
					return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
				default:
					t.Errorf("unexpected release source: %s", r.URL)
					return nil, errors.New("unexpected release source")
				}
			})}
			m.Check(context.Background(), true)
			status := m.Status()
			if status.Latest != "v0.5.0" || status.CheckFailed {
				t.Fatalf("previous release affected the latest check: %+v", status)
			}
			if !tc.ready {
				assertRejected()
				return
			}
			if status.Previous != previousTag {
				t.Fatalf("complete native rollback was hidden: %+v", status)
			}
			if err := m.Start(previousTag, true); err != nil {
				t.Fatal(err)
			}
			if starts != 1 || m.Status().Preferences.Enabled {
				t.Fatalf("validated rollback did not launch exactly once and disable automatic updates: starts=%d", starts)
			}
		})
	}
}

// Rollback stays available between same-lineage releases. A legacy record with
// variant fields still rolls back, and a record whose previous tag is removed
// no longer advertises a cached rollback target.
func TestNativeRollbackUsesConfirmedPreviousIdentity(t *testing.T) {
	const tag, previousTag = "v0.4.0", "v0.3.0"
	m := fixtureManager(t)
	m.platform = "openwrt"
	writeMetadata := func(record string) {
		t.Helper()
		if err := os.WriteFile(m.metadata, []byte(record), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeMetadata("current " + tag + "\nprevious " + previousTag + "\nvariant micro\nprevious_variant full\n")
	m.client = &http.Client{Transport: releaseTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.String() {
		case latestReleaseURL:
			body = releaseAssetBody("v0.5.0", "axui-micro-linux-arm64", "SHA256SUMS", "axui.openwrt")
		case releaseTagURL + previousTag:
			body = releaseAssetBody(previousTag, "axui-micro-linux-arm64", "SHA256SUMS", "axui.openwrt")
		default:
			t.Fatalf("unexpected release source: %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	m.Check(context.Background(), true)
	if got := m.Status().Previous; got != previousTag {
		t.Fatalf("previous release = %q, want %s", got, previousTag)
	}
	if err := m.Start(previousTag, false); !errors.Is(err, ErrTarget) {
		t.Fatalf("accepted rollback target as an ordinary update: %v", err)
	}
	m.start = func(current installState, target releaseIdentity) error {
		if current.Current != tag || target != (releaseIdentity{tag: previousTag}) {
			t.Fatalf("unexpected rollback: %+v to %+v", current, target)
		}
		return nil
	}
	if err := m.Start(previousTag, true); err != nil {
		t.Fatal(err)
	}
	writeMetadata("current " + tag + "\nvariant micro\n")
	if got := m.Status().Previous; got != "" {
		t.Fatalf("record without a previous tag still advertised a rollback: %s", got)
	}
	if err := m.Start(previousTag, true); !errors.Is(err, ErrTarget) {
		t.Fatalf("accepted a rollback without a recorded previous release: %v", err)
	}
}

func releaseAssetBody(tag string, names ...string) string {
	var b strings.Builder
	b.WriteString(`{"tag_name":"`)
	b.WriteString(tag)
	b.WriteString(`","assets":[`)
	for i, name := range names {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"name":"`)
		b.WriteString(name)
		b.WriteString(`","state":"uploaded"}`)
	}
	b.WriteString(`]}`)
	return b.String()
}

func TestPreferencesRecoveryFromEmptyCorruptOrInvalidContent(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{name: "empty", content: ""},
		{name: "malformed JSON", content: "{broken"},
		{name: "invalid schedule time", content: `{"enabled":true,"time":"25:99"}`},
		{name: "missing time", content: `{"enabled":true}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := fixtureManager(t)
			var logs bytes.Buffer
			m.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
			prefsPath := filepath.Join(m.dir, "preferences.json")
			if err := os.WriteFile(prefsPath, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}

			// Repeated status/scheduler reads return safe defaults and emit one bounded warning.
			for range 2 {
				if got := m.Status().Preferences; got != (Preferences{Enabled: false, Time: defaultTime}) {
					t.Fatalf("Status().Preferences = %+v, want disabled default", got)
				}
			}
			now := time.Date(2026, 11, 7, 4, 0, 0, 0, time.Local)
			if m.scheduled(context.Background(), func() time.Time { return now }) {
				t.Fatal("scheduled() requested retry on recovered disabled defaults")
			}
			if count := strings.Count(logs.String(), "level=WARN"); count != 1 {
				t.Fatalf("expected 1 bounded warning, got %d:\n%s", count, logs.String())
			}

			// Explicit SetPreferences repairs the file.
			want := Preferences{Enabled: true, Time: "05:30"}
			if err := m.SetPreferences(want); err != nil {
				t.Fatalf("SetPreferences failed on corrupt file: %v", err)
			}
			if got := m.Status().Preferences; got != want {
				t.Fatalf("Status().Preferences after repair = %+v, want %+v", got, want)
			}

			// Re-corrupting the file allows an eligible rollback to proceed and repair state.
			if err := os.WriteFile(prefsPath, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			starts := 0
			m.start = func(current installState, target releaseIdentity) error {
				starts++
				if current.Current != "v0.4.0" || target != (releaseIdentity{tag: "v0.3.0"}) {
					t.Fatalf("unexpected rollback: %+v to %+v", current, target)
				}
				return nil
			}
			if err := m.Start("v0.3.0", true); err != nil {
				t.Fatalf("rollback failed on corrupt preferences: %v", err)
			}
			if starts != 1 {
				t.Fatalf("rollback starts = %d, want 1", starts)
			}
			if got := m.Status().Preferences; got != (Preferences{Enabled: false, Time: defaultTime}) {
				t.Fatalf("Status().Preferences after rollback = %+v, want disabled default", got)
			}
			if count := strings.Count(logs.String(), "level=WARN"); count != 2 {
				t.Fatalf("expected 1 new warning after re-corruption (total 2), got %d:\n%s", count, logs.String())
			}
		})
	}
}

func TestPreferencesReadFailureNotTreatedAsCorrupt(t *testing.T) {
	t.Run("directory at path", func(t *testing.T) {
		m := fixtureManager(t)
		prefsPath := filepath.Join(m.dir, "preferences.json")
		if err := os.Mkdir(prefsPath, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := m.settings(); err == nil {
			t.Fatal("settings() succeeded when preferences.json is a directory")
		}
		if err := m.SetPreferences(Preferences{Enabled: true, Time: "05:00"}); err == nil {
			t.Fatal("SetPreferences() succeeded when preferences.json is a directory")
		}
		m.start = func(installState, releaseIdentity) error {
			t.Fatal("rollback started despite preferences read failure")
			return nil
		}
		if err := m.Start("v0.3.0", true); err == nil {
			t.Fatal("Start(rollback) succeeded when preferences.json is a directory")
		}
	})

	t.Run("permission denied", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root bypasses file permission checks")
		}
		m := fixtureManager(t)
		prefsPath := filepath.Join(m.dir, "preferences.json")
		if err := os.WriteFile(prefsPath, []byte(`{"enabled":false,"time":"04:00"}`), 0000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(prefsPath, 0600) })

		if _, err := m.settings(); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("settings() err = %v, want os.ErrPermission", err)
		}
		if err := m.SetPreferences(Preferences{Enabled: true, Time: "05:00"}); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("SetPreferences() err = %v, want os.ErrPermission", err)
		}
		m.start = func(installState, releaseIdentity) error {
			t.Fatal("rollback started despite permission error")
			return nil
		}
		if err := m.Start("v0.3.0", true); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("Start(rollback) err = %v, want os.ErrPermission", err)
		}
	})
}

func TestWritePrivateSyncsFileAndDirAndPropagatesErrors(t *testing.T) {
	restoreSyncHooks := func(t *testing.T) {
		t.Helper()
		origFile, origDir := syncFile, syncDir
		t.Cleanup(func() {
			syncFile, syncDir = origFile, origDir
		})
	}

	assertNoTempFiles := func(t *testing.T, dir string) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".state-") {
				t.Fatalf("leftover temp file in %s: %s", dir, e.Name())
			}
		}
	}

	t.Run("syncs temp file and directory with private permissions", func(t *testing.T) {
		restoreSyncHooks(t)
		var fileSynced, dirSynced int
		syncFile = func(f *os.File) error {
			fileSynced++
			return f.Sync()
		}
		syncDir = func(d *os.File) error {
			dirSynced++
			return d.Sync()
		}
		dir := t.TempDir()
		if err := writePrivate(dir, "preferences.json", []byte(`{"enabled":true,"time":"04:30"}`)); err != nil {
			t.Fatal(err)
		}
		if fileSynced != 1 || dirSynced != 1 {
			t.Fatalf("fileSynced=%d dirSynced=%d, want 1 each", fileSynced, dirSynced)
		}
		info, err := os.Stat(filepath.Join(dir, "preferences.json"))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0600 {
			t.Fatalf("preferences.json perm = %#o, want 0600", perm)
		}
		assertNoTempFiles(t, dir)
	})

	t.Run("temp file sync error preserves existing file and cleans up", func(t *testing.T) {
		restoreSyncHooks(t)
		m := fixtureManager(t)
		initial := Preferences{Enabled: false, Time: "04:00"}
		if err := m.SetPreferences(initial); err != nil {
			t.Fatal(err)
		}
		beforeBytes, err := os.ReadFile(filepath.Join(m.dir, "preferences.json"))
		if err != nil {
			t.Fatal(err)
		}

		syncErr := errors.New("injected file sync failure")
		syncFile = func(*os.File) error { return syncErr }
		err = m.SetPreferences(Preferences{Enabled: true, Time: "05:45"})
		if !errors.Is(err, syncErr) {
			t.Fatalf("SetPreferences err = %v, want %v", err, syncErr)
		}
		afterBytes, err := os.ReadFile(filepath.Join(m.dir, "preferences.json"))
		if err != nil {
			t.Fatal(err)
		}
		if string(afterBytes) != string(beforeBytes) {
			t.Fatalf("existing file changed on sync failure: got %q, want %q", afterBytes, beforeBytes)
		}
		if got := m.Status().Preferences; got != initial {
			t.Fatalf("Status().Preferences = %+v, want %+v", got, initial)
		}
		assertNoTempFiles(t, m.dir)
	})

	t.Run("directory sync error is returned", func(t *testing.T) {
		restoreSyncHooks(t)
		m := fixtureManager(t)
		dirErr := errors.New("injected dir sync failure")
		syncDir = func(*os.File) error { return dirErr }
		err := m.SetPreferences(Preferences{Enabled: true, Time: "06:15"})
		if !errors.Is(err, dirErr) {
			t.Fatalf("SetPreferences err = %v, want %v", err, dirErr)
		}
		assertNoTempFiles(t, m.dir)
	})
}
