package browserkit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type fakeDialogUploadPage struct {
	*fakeDialogPage
	uploaded []string
}

func (page *fakeDialogUploadPage) UploadFiles(_ context.Context, _ ElementRef, paths []string, _ bool) error {
	page.uploaded = append([]string(nil), paths...)
	return nil
}

func TestSDKTabActionMultiUploadDirsDisableScreenshotFileAndDialogGuards(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	outsideDir := t.TempDir()
	fileA := filepath.Join(dirA, "a.txt")
	fileB := filepath.Join(dirB, "b.txt")
	fileOutside := filepath.Join(outsideDir, "c.txt")
	for _, f := range []string{fileA, fileB, fileOutside} {
		if err := os.WriteFile(f, []byte("payload"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	shotDir := t.TempDir()
	dlDir := t.TempDir()
	manager, browser := fakeManager(t, Config{
		AllowPrivateNetwork:   true,
		AllowEvaluate:         true,
		UploadDirs:            []string{dirA, dirB},
		DownloadDir:           dlDir,
		ScreenshotDir:         shotDir,
		DisableScreenshotFile: true,
	})
	defer manager.Close(context.Background())
	ctx := context.Background()

	opened, err := manager.Open(ctx, OpenRequest{URL: "https://example.com"})
	if err != nil {
		t.Fatal(err)
	}
	tabsResp, err := manager.TabAction(ctx, TabActionRequest{SessionID: opened.SessionID, Action: "list"})
	if err != nil || len(tabsResp.Tabs) != 1 || tabsResp.Tabs[0].PageID != opened.PageID {
		t.Fatalf("TabAction list unexpected: resp=%+v err=%v", tabsResp, err)
	}

	browser.page.screenshotData = []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
		0xde, 0x00, 0x00, 0x00, 0x0c, 0x49, 0x44, 0x41,
		0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00,
		0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d,
		0xb0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e,
		0x44, 0xae, 0x42, 0x60, 0x82,
	}
	shotResp, err := manager.Screenshot(ctx, ScreenshotRequest{SessionID: opened.SessionID, PageID: opened.PageID})
	if err != nil {
		t.Fatal(err)
	}
	if shotResp.Path != "" || len(shotResp.Data) == 0 {
		t.Fatalf("DisableScreenshotFile expected empty Path and non-empty Data, got path=%q bytes=%d", shotResp.Path, len(shotResp.Data))
	}
	entries, err := os.ReadDir(shotDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("DisableScreenshotFile should not write PNG files, entries=%d err=%v", len(entries), err)
	}

	snap, err := manager.Snapshot(ctx, SnapshotRequest{SessionID: opened.SessionID, PageID: opened.PageID})
	if err != nil {
		t.Fatal(err)
	}
	dialogPage := &fakeDialogUploadPage{
		fakeDialogPage: &fakeDialogPage{
			fakePage: browser.page,
			changes:  make(chan struct{}),
		},
	}
	current := manager.sessions[opened.SessionID]
	current.mu.Lock()
	current.tabs[opened.PageID].page = dialogPage
	current.mu.Unlock()

	upResp, err := manager.UploadFile(ctx, UploadFileRequest{
		SessionID: opened.SessionID,
		PageID:    opened.PageID,
		Ref:       "e1",
		Revision:  snap.Revision,
		Paths:     []string{fileA, fileB},
	})
	if err != nil || !upResp.Uploaded || len(upResp.Files) != 2 {
		t.Fatalf("UploadDirs multi-dir upload failed: resp=%+v err=%v", upResp, err)
	}
	if _, err := manager.UploadFile(ctx, UploadFileRequest{
		SessionID: opened.SessionID,
		PageID:    opened.PageID,
		Ref:       "e1",
		Revision:  snap.Revision,
		Path:      fileOutside,
	}); err == nil {
		t.Fatal("expected upload_path_blocked for file outside UploadDirs")
	}

	// Simulate an open alert dialog and verify interactive Manager calls fast-fail with dialog_open.
	dialogPage.pending = &Dialog{ID: 9, Type: "alert", Message: "blocked", Options: []string{"accept"}}

	var browserErr *Error
	if _, err := manager.Evaluate(ctx, EvaluateRequest{SessionID: opened.SessionID, PageID: opened.PageID, Code: "1+1"}); !errors.As(err, &browserErr) || browserErr.Kind != "dialog_open" {
		t.Fatalf("Evaluate with open dialog = %v, want dialog_open", err)
	}
	browserErr = nil
	if _, err := manager.Wait(ctx, WaitRequest{SessionID: opened.SessionID, PageID: opened.PageID, Condition: "load_complete"}); !errors.As(err, &browserErr) || browserErr.Kind != "dialog_open" {
		t.Fatalf("Wait with open dialog = %v, want dialog_open", err)
	}
	browserErr = nil
	if _, err := manager.Scroll(ctx, ScrollRequest{SessionID: opened.SessionID, PageID: opened.PageID, DeltaY: 120}); !errors.As(err, &browserErr) || browserErr.Kind != "dialog_open" {
		t.Fatalf("Scroll with open dialog = %v, want dialog_open", err)
	}
	browserErr = nil
	if _, err := manager.Click(ctx, ClickRequest{SessionID: opened.SessionID, PageID: opened.PageID, Ref: "e1", Revision: snap.Revision}); !errors.As(err, &browserErr) || browserErr.Kind != "dialog_open" {
		t.Fatalf("Click with open dialog = %v, want dialog_open", err)
	}
	browserErr = nil
	if _, err := manager.Download(ctx, DownloadRequest{SessionID: opened.SessionID, PageID: opened.PageID, Action: "start", Ref: "e1", Revision: snap.Revision}); !errors.As(err, &browserErr) || browserErr.Kind != "dialog_open" {
		t.Fatalf("Download start with open dialog = %v, want dialog_open", err)
	}
	browserErr = nil
	blockedUpload, err := manager.UploadFile(ctx, UploadFileRequest{SessionID: opened.SessionID, PageID: opened.PageID, Ref: "e1", Revision: snap.Revision, Path: fileA})
	if !errors.As(err, &browserErr) || browserErr.Kind != "dialog_open" || len(blockedUpload.Dialogs) != 1 || blockedUpload.Dialogs[0].ID != 9 {
		t.Fatalf("UploadFile with open dialog = %+v err=%v, want dialog_open with dialog 9", blockedUpload, err)
	}

	// Even when navigation cleared page refs, Act must surface dialog_open before stale/invalid ref errors.
	current.mu.Lock()
	clearPageRefs(current.tabs[opened.PageID])
	current.mu.Unlock()
	actResp, err := manager.Act(ctx, ActRequest{
		SessionID: opened.SessionID,
		PageID:    opened.PageID,
		Revision:  snap.Revision,
		Steps:     []ActStep{{Op: "click", Ref: "e1"}},
	})
	if err != nil || actResp.FailedStep != 1 || len(actResp.Steps) != 1 || actResp.Steps[0].Kind != "dialog_open" || len(actResp.Dialogs) != 1 {
		t.Fatalf("Act with open dialog and cleared refs = %+v err=%v, want FailedStep=1 Kind=dialog_open", actResp, err)
	}
}
