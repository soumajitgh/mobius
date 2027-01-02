package integration_test

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

// uploadForm sends one multipart part named field to the attachments endpoint.
func uploadForm(t *testing.T, client *harness.Client, sessionID, field, name string, data []byte) *harness.Response {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile(field, name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = form.Close()
	return client.DoRaw(t, http.MethodPost, sessionsPath+"/"+sessionID+"/attachments", form.FormDataContentType(), &body)
}

func uploadAttachment(t *testing.T, client *harness.Client, sessionID, name string, data []byte) *harness.Response {
	t.Helper()
	return uploadForm(t, client, sessionID, "file", name, data)
}

func testPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestSessionAttachmentRoundTrip(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})

	var jpg, gifImage bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 5, 6)), nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&gifImage, image.NewPaletted(image.Rect(0, 0, 7, 8), color.Palette{color.Black}), nil); err != nil {
		t.Fatal(err)
	}
	// The server reads only the header of a WebP image, in each of its three formats.
	webp := func(chunk string, header ...byte) []byte {
		return append([]byte("RIFF\x16\x00\x00\x00WEBP"+chunk+"\x0a\x00\x00\x00"), header...)
	}

	for _, tc := range []struct {
		name, wantName, mime, ext string
		data                      []byte
		width, height             int
	}{
		{"screen shot.png", "screen shot.png", "image/png", ".png", testPNG(t, 3, 4), 3, 4},
		{`C:\pictures\photo.jpg`, "photo.jpg", "image/jpeg", ".jpg", jpg.Bytes(), 5, 6},
		// The type comes from the content, whatever the name says.
		{"moving.png", "moving.png", "image/gif", ".gif", gifImage.Bytes(), 7, 8},
		{"extended.webp", "extended.webp", "image/webp", ".webp", webp("VP8X", 0, 0, 0, 0, 8, 0, 0, 9, 0, 0), 9, 10},
		{"lossless.webp", "lossless.webp", "image/webp", ".webp", webp("VP8L", 0x2f, 10, 0xc0, 2, 0, 0, 0, 0, 0, 0), 11, 12},
		{"lossy.webp", "lossy.webp", "image/webp", ".webp", webp("VP8 ", 0, 0, 0, 0x9d, 0x01, 0x2a, 13, 0, 14, 0), 13, 14},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := uploadAttachment(t, env.authed, s.Id, tc.name, tc.data)
			got := harness.Decode[sessionhttp.SessionAttachment](t, resp, http.StatusCreated)
			if got.Name != tc.wantName || got.MimeType != tc.mime || got.Width != tc.width || got.Height != tc.height || got.Size != int64(len(tc.data)) {
				t.Fatalf("attachment = %+v", got)
			}
			if got.Url != sessionsPath+"/"+s.Id+"/attachments/"+got.Id {
				t.Fatalf("url = %q", got.Url)
			}
			resp.ExpectHeader(t, "Location", got.Url)

			// The sandbox mounts the state directory, so the file must be there.
			stored, err := os.ReadFile(filepath.Join(env.Workspace.SessionState(env.project.Id, s.Id), protocol.AttachmentDir, got.Id+tc.ext))
			if err != nil || !bytes.Equal(stored, tc.data) {
				t.Fatalf("stored file has %d bytes, %v", len(stored), err)
			}

			download := env.authed.Get(t, got.Url).ExpectStatus(t, http.StatusOK).
				ExpectHeader(t, "Content-Type", tc.mime).
				ExpectHeader(t, "X-Content-Type-Options", "nosniff").
				ExpectHeader(t, "Cache-Control", "private, max-age=31536000, immutable")
			if !bytes.Equal(download.Body, tc.data) {
				t.Fatalf("downloaded %d bytes, want the %d uploaded", len(download.Body), len(tc.data))
			}
		})
	}
}

func TestSessionAttachmentRejectsBadUploads(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	s := env.create(t, sessionhttp.CreateSessionInput{})
	image := testPNG(t, 1, 1)

	uploadForm(t, env.authed, s.Id, "picture", "a.png", image).ExpectInvalid(t, map[string]string{"file": "required"})
	uploadAttachment(t, env.authed, s.Id, "a.png", nil).ExpectInvalid(t, map[string]string{"file": "required"})
	env.authed.DoRaw(t, http.MethodPost, sessionsPath+"/"+s.Id+"/attachments", "image/png", bytes.NewReader(image)).
		ExpectInvalid(t, map[string]string{"file": "required"})
	env.authed.DoRaw(t, http.MethodPost, sessionsPath+"/"+s.Id+"/attachments", "multipart/form-data; boundary=x", strings.NewReader("--x\r\nbroken")).
		ExpectInvalid(t, map[string]string{"file": "invalid"})

	for name, data := range map[string][]byte{
		"text":          []byte("just text"),
		"svg":           []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
		"truncated PNG": image[:12],
		"broken WebP":   []byte("RIFF\x16\x00\x00\x00WEBPVP8?" + strings.Repeat("\x00", 20)),
	} {
		t.Run(name, func(t *testing.T) {
			uploadAttachment(t, env.authed, s.Id, "a.png", data).ExpectProblem(t, http.StatusUnsupportedMediaType, "unsupported_media_type")
		})
	}

	// One byte over the limit, and a body over the limit of the whole request.
	for _, size := range []int{session.MaxAttachmentBytes + 1, session.MaxAttachmentBytes + 1<<20} {
		uploadAttachment(t, env.authed, s.Id, "a.png", append(slices.Clone(image), make([]byte, size-len(image))...)).
			ExpectProblem(t, http.StatusRequestEntityTooLarge, "attachment_too_large")
	}

	if n := env.count(t, "session_attachments", "1 = 1"); n != 0 {
		t.Fatalf("rejected uploads stored %d attachments", n)
	}
	files, err := filepath.Glob(filepath.Join(env.Workspace.SessionState(env.project.Id, s.Id), protocol.AttachmentDir, "*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("rejected uploads left files %v, %v", files, err)
	}
}

func TestSessionAttachmentInTurn(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	text := env.create(t, sessionhttp.CreateSessionInput{})
	env.Runner.SetReady(func(_ protocol.StartRequest, ready *protocol.Event) {
		ready.PromptCapabilities = &protocol.PromptCapabilities{Image: true}
	})
	s := env.create(t, sessionhttp.CreateSessionInput{})
	upload := func(sessionID string) sessionhttp.SessionAttachment {
		t.Helper()
		return harness.Decode[sessionhttp.SessionAttachment](t,
			uploadAttachment(t, env.authed, sessionID, "shot.png", testPNG(t, 3, 4)), http.StatusCreated)
	}
	send := func(sessionID string, ids ...string) *harness.Response {
		t.Helper()
		return env.authed.Post(t, sessionsPath+"/"+sessionID+"/turns", sessionhttp.SendMessageInput{AttachmentIds: &ids})
	}

	// Images need no text, and naming one twice attaches it once.
	att := upload(s.Id)
	turn := harness.Decode[sessionhttp.SessionTurn](t, send(s.Id, att.Id, att.Id), http.StatusAccepted)
	if got := env.FinishTurn(t, env.authed, turn); got != "completed" {
		t.Fatalf("turn = %s", got)
	}
	want := protocol.ImageAttachment{ID: att.Id, MimeType: "image/png", Filename: att.Id + ".png", Name: "shot.png", Size: att.Size, Width: 3, Height: 4}
	prompts := env.Runner.Commands(s.Id, protocol.CommandPrompt)
	if len(prompts) != 1 || !slices.Equal(prompts[0].Images, []protocol.ImageAttachment{want}) {
		t.Fatalf("prompts = %+v, want one with image %+v", prompts, want)
	}
	page := harness.Decode[sessionhttp.SessionEventPage](t, env.authed.Get(t, sessionsPath+"/"+s.Id+"/events?limit=1"), http.StatusOK)
	if images := page.Events[0].Images; images == nil || len(*images) != 1 || (*images)[0].Url != att.Url {
		t.Fatalf("user message = %+v, want the image", page.Events[0])
	}

	// An attachment belongs to the session it was uploaded to.
	env.authed.Get(t, sessionsPath+"/"+text.Id+"/attachments/"+att.Id).ExpectProblem(t, http.StatusNotFound, "not_found")
	send(text.Id, att.Id).ExpectProblem(t, http.StatusBadRequest, "invalid_input")
	send(s.Id, "abcdefghijkl").ExpectProblem(t, http.StatusBadRequest, "invalid_input")
	send(s.Id, "Not-An-ID").ExpectProblem(t, http.StatusBadRequest, "invalid_input")
	tooMany := slices.Repeat([]string{att.Id}, session.MaxMessageImages+1)
	send(s.Id, tooMany...).ExpectInvalid(t, map[string]string{"attachment_ids": "max"})

	// This session's harness did not advertise image input.
	send(text.Id, upload(text.Id).Id).ExpectProblem(t, http.StatusUnprocessableEntity, "unsupported_capability")
	if events := env.transcript(t, text.Id); len(events) != 0 {
		t.Fatalf("refused messages were recorded: %+v", events)
	}

	// The record alone is not enough when the file is gone.
	if err := os.RemoveAll(filepath.Join(env.Workspace.SessionState(env.project.Id, s.Id), protocol.AttachmentDir)); err != nil {
		t.Fatal(err)
	}
	env.authed.Get(t, att.Url).ExpectProblem(t, http.StatusNotFound, "not_found")
}

func TestSessionCommandsFollowHarness(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	commands := func(id string) []sessionhttp.SessionCommand {
		t.Helper()
		return harness.Decode[sessionhttp.SessionCommandList](t, env.authed.Get(t, sessionsPath+"/"+id+"/commands"), http.StatusOK).Commands
	}
	if got := commands(env.create(t, sessionhttp.CreateSessionInput{}).Id); got == nil || len(got) != 0 {
		t.Fatalf("commands = %+v, want an empty list", got)
	}

	env.Runner.SetReady(func(_ protocol.StartRequest, ready *protocol.Event) {
		ready.Commands = []protocol.AvailableCommand{
			{Name: "review", Description: "Review the changes", InputHint: "[path]"},
			{Name: "compact"},
		}
	})
	s := env.create(t, sessionhttp.CreateSessionInput{})
	got := commands(s.Id)
	if len(got) != 2 || got[0].Name != "review" || *got[0].Description != "Review the changes" || *got[0].InputHint != "[path]" ||
		got[1].Name != "compact" || got[1].Description != nil || got[1].InputHint != nil {
		t.Fatalf("commands = %+v", got)
	}

	// The harness may change its commands at any time, and they outlive the host.
	env.Runner.EmitTo(t, s.Id, protocol.Event{Type: protocol.EventCommandsUpdated, Commands: []protocol.AvailableCommand{{Name: "deploy"}}})
	harness.Eventually(t, "the new commands", func() bool {
		list, err := env.Sessions.Commands(t.Context(), s.Id)
		return err == nil && len(list) == 1
	})
	env.authed.Delete(t, sessionsPath+"/"+s.Id+"/runtime").ExpectStatus(t, http.StatusNoContent)
	if got := commands(s.Id); len(got) != 1 || got[0].Name != "deploy" {
		t.Fatalf("commands = %+v, want deploy", got)
	}
}
