package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"thefactory/internal/store"
)

const (
	// MaxAttachmentBytes caps one image.
	MaxAttachmentBytes = 8 << 20
	// maxCardAttachments caps the images on one card, which every agent
	// run of the card receives.
	maxCardAttachments = 20
)

// imageExt maps the image types the board accepts to a file extension. The
// type is sniffed from the bytes, never taken from the upload. SVG is left
// out: it can carry script.
var imageExt = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

// AddAttachment stores an image for a project. With cardID it is attached to
// that card; without, it waits to be sent with an idea chat message.
func (e *Engine) AddAttachment(ctx context.Context, projectID, cardID int64, name string, data []byte) (*store.Attachment, error) {
	if len(data) == 0 {
		return nil, invalid("empty file")
	}
	if len(data) > MaxAttachmentBytes {
		return nil, invalid("image is larger than %d MB", MaxAttachmentBytes>>20)
	}
	mime := http.DetectContentType(data)
	if _, ok := imageExt[mime]; !ok {
		return nil, invalid("only PNG, JPEG, GIF and WebP images can be attached (got %s)", mime)
	}
	a := &store.Attachment{ProjectID: projectID, Name: cleanAttachmentName(name), Mime: mime, Blob: data, SHA256: sha(data)}
	if cardID != 0 {
		c, err := e.Store.GetCard(ctx, cardID)
		if err != nil {
			return nil, err
		}
		have, err := e.Store.ListCardAttachments(ctx, cardID)
		if err != nil {
			return nil, err
		}
		if len(have) >= maxCardAttachments {
			return nil, invalid("a card holds at most %d images", maxCardAttachments)
		}
		a.ProjectID, a.CardID = c.ProjectID, &cardID
	} else if _, err := e.Store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	if err := e.Store.AddAttachment(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

// DeleteAttachment removes a card's image. Images sent in an idea chat stay:
// they are part of the conversation.
func (e *Engine) DeleteAttachment(ctx context.Context, id int64) error {
	a, err := e.Store.GetAttachment(ctx, id)
	if err != nil {
		return err
	}
	if a.CardID == nil {
		return invalid("only a card's images can be removed")
	}
	return e.Store.DeleteAttachment(ctx, id)
}

func cleanAttachmentName(name string) string {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	if name == "." || name == "/" {
		name = ""
	}
	if r := []rune(name); len(r) > 120 {
		name = string(r[:120])
	}
	return name
}

// stagedImage is an attachment copied into a run's handoff folder.
type stagedImage struct {
	ID   int64
	Name string
	Rel  string // relative to the run's directory (worktree or clone)
	Abs  string
}

// runImages returns the attachments an agent run sees: the card's, then the
// ones the request names (an idea chat's).
func (e *Engine) runImages(ctx context.Context, req agentReq) ([]*store.Attachment, error) {
	var out []*store.Attachment
	if req.Card != nil {
		as, err := e.Store.ListCardAttachments(ctx, req.Card.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, as...)
	}
	return append(out, req.Images...), nil
}

// stageImages writes a run's images into <runDir>/images/ so the agent can
// open them with its file tools (and Codex can attach them to the prompt).
func (e *Engine) stageImages(ctx context.Context, req agentReq, runDir, runRel string) ([]stagedImage, error) {
	as, err := e.runImages(ctx, req)
	if err != nil {
		return nil, err
	}
	var out []stagedImage
	for _, meta := range as {
		a, err := e.Store.GetAttachment(ctx, meta.ID)
		if errors.Is(err, store.ErrNotFound) {
			continue // removed since it was listed
		}
		if err != nil {
			return nil, err
		}
		file := fmt.Sprintf("%d%s", a.ID, imageExt[a.Mime])
		abs := filepath.Join(runDir, "images", file)
		if err := e.Runner.WriteFile(ctx, abs, a.Blob); err != nil {
			return nil, err
		}
		out = append(out, stagedImage{ID: a.ID, Name: a.Name, Rel: filepath.ToSlash(filepath.Join(runRel, "images", file)), Abs: abs})
	}
	return out, nil
}

// imagesSection lists the staged images in the context pack.
func imagesSection(imgs []stagedImage) section {
	var b strings.Builder
	b.WriteString("The human attached these images. Open each one with your file-reading tool and use what it shows (screenshots, mockups, error messages) as part of the task.\n\n")
	for _, im := range imgs {
		name := im.Name
		if name == "" {
			name = "untitled"
		}
		fmt.Fprintf(&b, "- `%s`: image %d, %q\n", im.Rel, im.ID, name)
	}
	return section{Title: "Attached images", Body: b.String(), Data: true}
}
