package bridge

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"syscall"
	"time"

	"pissbox/host/bridge/services/clipboard"
)

type clipboardJob struct {
	agent, id, text string
	desktop         *clipboard.DesktopEnvironment
	shellCommand    bool
	image           bool
	deadline        time.Time
}

type clipboardResult struct {
	agent    string
	response agentResponse
	image    []byte
}

type clipboardImageFile struct {
	agent, name string
	dir         *os.Root
	expires     time.Time
}

// Serialize clipboard operations without blocking messaging or readiness.
func (r *messageRouter) startClipboardWorker(ctx context.Context) <-chan struct{} {
	r.clipboardJobs = make(chan clipboardJob, 8)
	r.clipboardResults = make(chan clipboardResult, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case job := <-r.clipboardJobs:
				operation, cancel := context.WithDeadline(ctx, job.deadline)
				var result any
				var image []byte
				var err error
				if job.image {
					image, err = clipboard.ReadImage(operation, job.desktop)
				} else if job.shellCommand {
					result, err = clipboard.CopyCommand(operation, job.desktop, job.text)
				} else {
					var backend string
					backend, err = clipboard.Copy(operation, job.desktop, job.text)
					result = map[string]string{"backend": backend}
				}
				cancel()
				response := agentResponse{Version: 1, ID: job.id, Status: "ok", Result: result}
				if err != nil {
					response.Status, response.Error, response.Result = "failed", err.Error(), nil
				}
				select {
				case r.clipboardResults <- clipboardResult{agent: job.agent, response: response, image: image}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return done
}

func (r *messageRouter) queueClipboard(a *liveAgent, req agentRequest, response *agentResponse) bool {
	if req.Op == "clipboard_image" {
		if a.desktop == nil || !a.desktop.AllowImages {
			response.Error = "host clipboard image access is disabled for this launch; check [clipboard] images in the host config and reattach"
			return false
		}
		if r.clipboardJobs == nil {
			response.Error = "clipboard service unavailable; rebuild and reload the host bridge"
			return false
		}
		select {
		case r.clipboardJobs <- clipboardJob{agent: a.identity.ID, id: req.ID, desktop: a.desktop, image: true, deadline: time.Now().Add(8 * time.Second)}:
			a.requests[req.ID] = nil
			return true
		default:
			response.Error = "clipboard request queue full; no operation performed"
			return false
		}
	}
	if req.ClipboardText == nil {
		response.Error = "clipboard text is required"
		return false
	}
	if err := clipboard.ValidateText(*req.ClipboardText); err != nil {
		response.Error = err.Error()
		return false
	}
	if req.ClipboardShellCommand {
		// The prepared command is returned for verbatim display. Reserve space
		// for its fixed wrapper and response envelope before any clipboard write.
		encoded, _ := json.Marshal(*req.ClipboardText)
		if len(encoded) > maxRecordBytes-1024 {
			response.Error = "prepared command cannot fit the bridge response; shorten the command"
			return false
		}
	}
	if r.clipboardJobs == nil {
		response.Error = "clipboard service unavailable; rebuild and reload the host bridge"
		return false
	}
	select {
	case r.clipboardJobs <- clipboardJob{agent: a.identity.ID, id: req.ID, text: *req.ClipboardText, desktop: a.desktop, shellCommand: req.ClipboardShellCommand, deadline: time.Now().Add(8 * time.Second)}:
		a.requests[req.ID] = nil
		return true
	default:
		response.Error = "clipboard request queue full; no operation performed"
		return false
	}
}

// Binary images bypass the small JSON record limit. The router owns the file
// until it is consumed or expires, and removes it on agent retirement/shutdown.
func (r *messageRouter) publishClipboardImage(a *liveAgent, result *clipboardResult) {
	if len(r.clipboardImages) >= 8 {
		result.response.Status, result.response.Error = "failed", "clipboard image transfer limit reached"
		return
	}
	dir, err := recordDirectory(a.root, "responses")
	if err != nil {
		result.response.Status, result.response.Error = "failed", "cannot open clipboard response directory"
		return
	}
	name := result.response.ID + ".png"
	file, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err == nil {
		var written int
		written, err = file.Write(result.image)
		if err == nil && written != len(result.image) {
			err = io.ErrShortWrite
		}
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			dir.Remove(name)
		}
	}
	if err != nil {
		dir.Close()
		result.response.Status, result.response.Error = "failed", "cannot publish clipboard image"
		return
	}
	r.clipboardImages = append(r.clipboardImages, clipboardImageFile{agent: a.identity.ID, name: name, dir: dir, expires: time.Now().Add(20 * time.Second)})
	result.response.Result = map[string]any{"mimeType": "image/png", "size": len(result.image)}
}

func (r *messageRouter) cleanClipboardImages(now time.Time, agent string) {
	kept := r.clipboardImages[:0]
	for _, image := range r.clipboardImages {
		_, err := image.dir.Lstat(image.name)
		if agent == "*" || agent == image.agent || !now.Before(image.expires) || os.IsNotExist(err) {
			image.dir.Remove(image.name)
			image.dir.Close()
		} else {
			kept = append(kept, image)
		}
	}
	r.clipboardImages = kept
}
