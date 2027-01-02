package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
)

type fakeComposerService struct {
	sess        session.Session
	commands    []session.AvailableCommand
	files       session.WorkspaceFiles
	attachments map[string]struct {
		meta session.ImageAttachment
		path string
	}
	dir     string
	lastMsg session.MessageInput
	sendErr error
}

func (f *fakeComposerService) List(context.Context, string) ([]session.Session, error) {
	return []session.Session{f.sess}, nil
}
func (f *fakeComposerService) Get(_ context.Context, id string) (*session.Session, error) {
	if id != f.sess.ID {
		return nil, session.ErrNotFound
	}
	cp := f.sess
	return &cp, nil
}
func (f *fakeComposerService) Create(context.Context, session.CreateRequest) (*session.Session, error) {
	return &f.sess, nil
}
func (f *fakeComposerService) Delete(context.Context, string) error { return nil }
func (f *fakeComposerService) Transcript(context.Context, string) (session.Transcript, error) {
	return session.Transcript{}, nil
}
func (f *fakeComposerService) Subscribe(context.Context, string, int64) (<-chan session.Event, error) {
	return nil, nil
}
func (f *fakeComposerService) Send(_ context.Context, _ string, text string) error {
	f.lastMsg = session.MessageInput{Text: text}
	return f.sendErr
}
func (f *fakeComposerService) SendMessage(_ context.Context, _ string, input session.MessageInput) error {
	f.lastMsg = input
	return f.sendErr
}
func (f *fakeComposerService) Cancel(context.Context, string) error { return nil }
func (f *fakeComposerService) SetProfile(context.Context, string, string) error {
	return nil
}
func (f *fakeComposerService) SetApproval(context.Context, string, session.Approval) error {
	return nil
}
func (f *fakeComposerService) ReplyPermission(context.Context, string, string, string) error {
	return nil
}
func (f *fakeComposerService) Commands(context.Context, string) ([]session.AvailableCommand, error) {
	return f.commands, nil
}
func (f *fakeComposerService) Files(context.Context, string) (session.WorkspaceFiles, error) {
	return f.files, nil
}
func (f *fakeComposerService) SaveImageAttachment(_ context.Context, _ string, name string, data []byte) (*session.ImageAttachment, error) {
	id := nanoid.New()
	full := filepath.Join(f.dir, id+".png")
	if err := os.WriteFile(full, data, 0o600); err != nil {
		return nil, err
	}
	meta := session.ImageAttachment{
		ID: id, MimeType: "image/png", Filename: id + ".png", Name: name, Size: int64(len(data)), Width: 4, Height: 4, CreatedAt: time.Now().UTC(),
	}
	f.attachments[id] = struct {
		meta session.ImageAttachment
		path string
	}{meta: meta, path: full}
	return &meta, nil
}
func (f *fakeComposerService) OpenImageAttachment(_ context.Context, _ string, id string) (*session.ImageAttachment, string, error) {
	a, ok := f.attachments[id]
	if !ok {
		return nil, "", session.ErrNotFound
	}
	return &a.meta, a.path, nil
}

func TestSessionComposerEndpoints(t *testing.T) {
	ownerID := uuid.New()
	sessID := nanoid.New()
	svc := &fakeComposerService{
		sess: session.Session{
			ID: sessID, ProjectID: nanoid.New(), OwnerID: ownerID, ProfileID: "prof_1",
			Status: session.Ready, Approval: session.ApprovalAuto, HarnessKind: session.HarnessClaude,
			PromptCapabilities: session.PromptCapabilities{Image: true},
			CreatedAt:          time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		},
		commands: []session.AvailableCommand{
			{Name: "compact", Description: "Compact conversation"},
			{Name: "review", Description: "Review changes", InputHint: "branch or file"},
		},
		files: session.WorkspaceFiles{
			Files: []session.WorkspaceFile{
				{Path: "server/main.go", Size: 120, GitStatus: "modified", RecentRank: 1},
				{Path: "mobile/src/app.tsx", Size: 80},
			},
		},
		attachments: map[string]struct {
			meta session.ImageAttachment
			path string
		}{},
		dir: t.TempDir(),
	}

	r := chi.NewRouter()
	auth := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, middleware.With(req, identity.Principal{User: identity.Account{ID: ownerID, IsActive: true}}))
		})
	}
	deps := SessionDependencies{Sessions: svc, Conversations: svc}
	authed := r.With(auth)
	group := httpkit.NewSpec().Authenticated(authed)
	SessionRoutes(group, group, group, group, deps)

	// 1. Commands endpoint.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+sessID+"/commands", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /commands = %d: %s", rec.Code, rec.Body.String())
	}
	var cmdList httpkit.Envelope[SessionCommandList]
	if err := json.Unmarshal(rec.Body.Bytes(), &cmdList); err != nil || len(cmdList.Data.Commands) != 2 || cmdList.Data.Commands[0].Name != "compact" {
		t.Fatalf("cmdList = %+v, err = %v", cmdList, err)
	}

	// 2. Files endpoint.
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+sessID+"/workspace/files", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /files = %d: %s", rec.Code, rec.Body.String())
	}
	var fileList httpkit.Envelope[SessionFileList]
	if err := json.Unmarshal(rec.Body.Bytes(), &fileList); err != nil || len(fileList.Data.Files) != 2 || fileList.Data.Files[0].Path != "server/main.go" {
		t.Fatalf("fileList = %+v, err = %v", fileList, err)
	}

	// 3. Upload + fetch image attachment.
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	part, _ := mw.CreateFormFile("file", "screen.png")
	_, _ = part.Write(pngBuf.Bytes())
	_ = mw.Close()

	upReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+sessID+"/attachments", &mp)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, upReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /attachments = %d: %s", rec.Code, rec.Body.String())
	}
	var att httpkit.Envelope[SessionAttachment]
	if err := json.Unmarshal(rec.Body.Bytes(), &att); err != nil || att.Data.Id == "" || att.Data.MimeType != "image/png" {
		t.Fatalf("att = %+v, err = %v", att, err)
	}

	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, att.Data.Url, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("GET attachment = %d, ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}

	// The cap covers the whole upload, not just the file part.
	var large bytes.Buffer
	mw = multipart.NewWriter(&large)
	field, _ := mw.CreateFormField("padding")
	_, _ = field.Write(make([]byte, maxAttachmentUploadBody))
	part, _ = mw.CreateFormFile("file", "screen.png")
	_, _ = part.Write(pngBuf.Bytes())
	_ = mw.Close()
	upReq = httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+sessID+"/attachments", &large)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, upReq)
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "attachment_too_large") {
		t.Fatalf("large POST /attachments = %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Send message with references + image attachment + empty text allowed when attachments present.
	body := `{"text":"Check this","references":[{"path":"server/main.go","kind":"file"}],"attachment_ids":["` + att.Data.Id + `"]}`
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+sessID+"/turns", bytes.NewBufferString(body)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /messages = %d: %s", rec.Code, rec.Body.String())
	}
	if len(svc.lastMsg.References) != 1 || svc.lastMsg.References[0].Path != "server/main.go" || len(svc.lastMsg.AttachmentIDs) != 1 || svc.lastMsg.AttachmentIDs[0] != att.Data.Id {
		t.Fatalf("lastMsg = %+v", svc.lastMsg)
	}
}
