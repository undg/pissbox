package clipboard

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/png"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// MaxImageBytes bounds one clipboard image and its mailbox transfer.
const MaxImageBytes = 10 * 1024 * 1024

// macOS exposes screenshots as PNG or TIFF. JXA uses the system AppKit without
// requiring a compiler or installing a host helper. The script emits only PNG.
const macImageScript = `ObjC.import('AppKit');
var pb = $.NSPasteboard.generalPasteboard;
var data = pb.dataForType($.NSPasteboardTypePNG);
if (!data || data.isNil()) {
  var image = $.NSImage.alloc.initWithPasteboard(pb);
  if (!image || image.isNil()) { ''; } else {
    var rep = $.NSBitmapImageRep.imageRepWithData(image.TIFFRepresentation);
    data = rep.representationUsingTypeProperties($.NSBitmapImageFileTypePNG, $({}));
  }
}
if (!data || data.isNil()) { ''; }
else if (data.length > 10485760) { throw new Error('image too large'); }
else { ObjC.unwrap(data.base64EncodedStringWithOptions(0)); }`

type boundedOutput struct {
	bytes.Buffer
	limit int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New("clipboard image too large")
	}
	return b.Buffer.Write(p)
}

func imageCommand(ctx context.Context, desktop *DesktopEnvironment, limit int, args ...string) ([]byte, error) {
	attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(attempt, args[0], args[1:]...)
	cmd.Env = desktop.Environ()
	cmd.WaitDelay = 100 * time.Millisecond
	out := &boundedOutput{limit: limit}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return nil, errors.New("host clipboard image unavailable or too large")
	}
	return out.Bytes(), nil
}

// ReadImage reads only PNG image data when the host registration allows it.
func ReadImage(ctx context.Context, desktop *DesktopEnvironment) ([]byte, error) {
	return readImage(ctx, runtime.GOOS, desktop)
}

func readImage(ctx context.Context, platform string, desktop *DesktopEnvironment) ([]byte, error) {
	if desktop == nil || !desktop.AllowImages {
		return nil, errors.New("host clipboard image access is disabled for this launch; check [clipboard] images in the host config and reattach")
	}
	var data []byte
	var err error
	switch platform {
	case "darwin":
		var encoded []byte
		encoded, err = imageCommand(ctx, desktop, base64.StdEncoding.EncodedLen(MaxImageBytes)+2, "osascript", "-l", "JavaScript", "-e", macImageScript)
		if err == nil {
			data, err = base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
		}
	case "linux":
		if desktop.WaylandDisplay != "" {
			var types []byte
			types, err = imageCommand(ctx, desktop, 16*1024, "wl-paste", "--list-types")
			if err == nil {
				if !strings.Contains("\n"+string(types)+"\n", "\nimage/png\n") {
					return nil, errors.New("host clipboard has no PNG image")
				}
				data, err = imageCommand(ctx, desktop, MaxImageBytes, "wl-paste", "--type", "image/png", "--no-newline")
				break
			}
		}
		if desktop.Display != "" {
			data, err = imageCommand(ctx, desktop, MaxImageBytes, "xclip", "-selection", "clipboard", "-t", "image/png", "-o")
		} else {
			err = errors.New("host desktop unavailable")
		}
	default:
		err = errors.New("host clipboard images are unsupported on this platform")
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > MaxImageBytes {
		return nil, errors.New("host clipboard has no PNG image or image exceeds 10 MiB")
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 40_000_000 {
		return nil, errors.New("host clipboard contains an invalid or oversized PNG image")
	}
	return data, nil
}
