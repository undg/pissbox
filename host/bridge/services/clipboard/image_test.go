package clipboard

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestReadImageUsesOptedInHostDesktop(t *testing.T) {
	dir := clipboardDirectory(t)
	t.Setenv("PATH", dir)
	data := testPNG(t)
	imageFile := filepath.Join(dir, "image")
	if err := os.WriteFile(imageFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IMAGE_FIXTURE", imageFile)
	macFile := filepath.Join(dir, "base64")
	if err := os.WriteFile(macFile, []byte(base64.StdEncoding.EncodeToString(data)), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IMAGE_BASE64", macFile)
	for name, script := range map[string]string{
		"wl-paste":  "#!/bin/sh\nif [ \"$1\" = --list-types ]; then printf 'image/png\\n'; else /bin/cat \"$IMAGE_FIXTURE\"; fi\n",
		"xclip":     "#!/bin/sh\n/bin/cat \"$IMAGE_FIXTURE\"\n",
		"osascript": "#!/bin/sh\n/bin/cat \"$IMAGE_BASE64\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		platform string
		desktop  DesktopEnvironment
	}{
		{"darwin", DesktopEnvironment{AllowImages: true}},
		{"linux", DesktopEnvironment{AllowImages: true, WaylandDisplay: "wayland-1"}},
		{"linux", DesktopEnvironment{AllowImages: true, Display: ":1"}},
	} {
		got, err := readImage(context.Background(), tc.platform, &tc.desktop)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("%s: image=%d bytes err=%v", tc.platform, len(got), err)
		}
	}
	if _, err := readImage(context.Background(), "darwin", &DesktopEnvironment{}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wl-paste"), []byte("#!/bin/sh\nprintf 'text/plain\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := readImage(context.Background(), "linux", &DesktopEnvironment{AllowImages: true, WaylandDisplay: "wayland-1", Display: ":1"})
	if err == nil || !strings.Contains(err.Error(), "no PNG") {
		t.Fatalf("must not fall back to stale X11: %v", err)
	}
	if err := os.WriteFile(imageFile, []byte("not an image"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readImage(context.Background(), "linux", &DesktopEnvironment{AllowImages: true, Display: ":1"}); err == nil {
		t.Fatal("invalid PNG accepted")
	}
}

func TestImageOptInComesFromHostEnvironment(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{{"", false}, {"true", false}, {"1", true}} {
		t.Setenv("PISSBOX_CLIPBOARD_IMAGES", tc.value)
		if got := CurrentDesktop().AllowImages; got != tc.want {
			t.Fatalf("opt-in %q = %v", tc.value, got)
		}
	}
}

func TestImageOutputLimit(t *testing.T) {
	out := &boundedOutput{limit: 4}
	if _, err := out.Write([]byte("1234")); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Write([]byte("5")); err == nil {
		t.Fatal("accepted oversized output")
	}
}
