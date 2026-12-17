//go:build integration && darwin

package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cloudenest_go/internal/app"
	"cloudenest_go/internal/config"
	"cloudenest_go/internal/indexqueue"
	"cloudenest_go/model"
)

// Populated only by the opt-in frpnative build; ordinary UI/CI needs no FRP binary.
var nativeUIFRPAgentSetup func(*testing.T, *fixture, *httptest.Server, string, map[string]any, *func())

// TestMacOSNativeUIFixture serves real disposable routes for the dedicated native
// UI harness. Normal CI skips this manual, bounded fixture.
func TestMacOSNativeUIFixture(t *testing.T) {
	dir := os.Getenv("CLOUDNEST_NATIVE_UI_FIXTURE_DIR")
	if dir == "" {
		t.Skip("set CLOUDNEST_NATIVE_UI_FIXTURE_DIR for native UI acceptance")
	}
	absolute, err := filepath.Abs(dir)
	parent := filepath.Dir(absolute)
	if err != nil || !strings.HasPrefix(filepath.Base(absolute), "cloudnest-native-ui-") ||
		(parent != "/tmp" && parent != "/private/tmp" && parent != filepath.Clean(os.TempDir())) {
		t.Fatal("a dedicated cloudnest-native-ui-* temporary directory is required")
	}
	if err := os.MkdirAll(absolute, 0700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(absolute)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("native UI fixture must be a real private directory")
	}
	if err := os.Chmod(absolute, 0700); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	var auditSeed *nativeAuditSeed
	var advanceAudit sync.Once
	if os.Getenv("CLOUDNEST_NATIVE_UI_AUDIT") == "1" {
		admin := model.Role{RoleName: "admin"}
		if err := f.db.Where("role_name=?", "admin").FirstOrCreate(&admin).Error; err != nil {
			t.Fatal(err)
		}
		if err := f.db.Create(&model.UserRole{UserID: f.aliceID, RoleID: admin.ID}).Error; err != nil {
			t.Fatal(err)
		}
		seed := seedNativeAudit(t, f, false)
		auditSeed = &seed
	}
	if os.Getenv("CLOUDNEST_NATIVE_UI_SETTINGS") == "1" {
		admin := model.Role{RoleName: "admin"}
		if err := f.db.Where("role_name=?", "admin").FirstOrCreate(&admin).Error; err != nil {
			t.Fatal(err)
		}
		if err := f.db.Create(&model.UserRole{UserID: f.aliceID, RoleID: admin.ID}).Error; err != nil {
			t.Fatal(err)
		}
		keys := []string{"share_default_expire_hours", "peak_window_enabled", "peak_window_start", "peak_window_end"}
		preserveSettings(t, f, keys)
		rateSetting(t, f, keys[0], "24")
		rateSetting(t, f, keys[1], "0")
		rateSetting(t, f, keys[2], "08:00")
		rateSetting(t, f, keys[3], "20:00")
	}
	aiLive := os.Getenv("CLOUDNEST_NATIVE_UI_AI") == "1"
	aiFaultMarker := ""
	if aiLive {
		f.cfg.AIOllamaBaseURL = "http://127.0.0.1:11434"
		if os.Getenv("CLOUDNEST_NATIVE_UI_AI_FAULT_PROXY") == "1" {
			// Only this manual fixture passes through the private proxy. A
			// marker injects 503 without stopping the shared real model server.
			aiFaultMarker = filepath.Join(absolute, "model-unavailable")
			transport := &http.Transport{Proxy: nil}
			defer transport.CloseIdleConnections()
			proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "127.0.0.1:11434"})
			proxy.Transport = transport
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /api/tags", "POST /api/show", "POST /api/embed", "POST /api/chat", "POST /api/generate":
				default:
					http.NotFound(w, r)
					return
				}
				if _, err := os.Stat(aiFaultMarker); err == nil || !errors.Is(err, os.ErrNotExist) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = io.WriteString(w, `{"error":"private acceptance provider outage"}`)
					return
				}
				proxy.ServeHTTP(w, r)
			}))
			defer provider.Close()
			f.cfg.AIOllamaBaseURL = provider.URL
		}
		f.cfg.AIEmbeddingModel = "qwen3-embedding:0.6b"
		// Real manual acceptance uses the production new-install defaults, not
		// disposableConfig's one-second provider-failure budget or old 4B
		// protocol-fixture vision helper. Other integration fixtures retain them.
		f.cfg.AIOCRModel = config.DefaultVisionModel
		f.cfg.AIOllamaModel = config.DefaultGenerationModel
		f.cfg.AITimeoutSec = 120
		f.cfg.AIPDFBinDir = os.Getenv("CLOUDNEST_TEST_POPPLER_BIN")
		guide, err := filepath.Abs("../../docs/delivery/11-deployment-guide.md")
		if err != nil {
			t.Fatal(err)
		}
		f.cfg.AIGuideDocPath = guide
		f.router = fixtureRouter(app.NewContainer(f.cfg, f.db, f.rdb).NewRouter())
	}
	if os.Getenv("CLOUDNEST_NATIVE_UI_LARGE_FILE") == "1" {
		rateSetting(t, f, "upload_speed_limit_kbps", "10240")
		rateSetting(t, f, "download_speed_limit_kbps", "10240")
	}
	slow := os.Getenv("CLOUDNEST_NATIVE_UI_SLOW_TRANSFERS") == "1"
	captureEnrollment := os.Getenv("CLOUDNEST_NATIVE_UI_CAPTURE_ENROLLMENT") == "1"
	tracePublic := os.Getenv("CLOUDNEST_NATIVE_UI_PUBLIC_SHARE_TRACE") == "1"
	var traceMu sync.Mutex
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auditSeed != nil && r.URL.Path == "/api/operation-logs" && r.URL.Query().Get("cursor_mode") == "1" && r.URL.Query().Get("action") == auditSeed.Action && r.URL.Query().Get("all") == "0" && r.URL.Query().Get("snapshot_id") == "" {
			handled := false
			advanceAudit.Do(func() {
				handled = true
				recorder := httptest.NewRecorder()
				f.router.ServeHTTP(recorder, r)
				var page auditCursorResponse
				if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil || recorder.Code != 200 || page.Pagination.Total != 55 {
					t.Error("initial native GUI audit range not captured")
				}
				row := model.OperationLog{UserID: &f.aliceID, Action: auditSeed.Action, Status: "success", Detail: "inserted after native first range", CreateTime: auditSeed.Date}
				if err := f.db.Create(&row).Error; err != nil {
					t.Error(err)
				}
				for key, values := range recorder.Header() {
					w.Header()[key] = values
				}
				w.WriteHeader(recorder.Code)
				_, _ = w.Write(recorder.Body.Bytes())
			})
			if handled {
				return
			}
		}
		if tracePublic && strings.HasPrefix(r.URL.Path, "/api/public/shares/") {
			// Observe only presence, never credentials, capability paths, query
			// values or body bytes. Pass the actual streaming writer through.
			event := map[string]any{"utc": time.Now().UTC(), "method": r.Method,
				"download": strings.HasSuffix(r.URL.Path, "/download"), "authorization": r.Header.Get("Authorization") != "",
				"cookie": r.Header.Get("Cookie") != "", "passcode": r.Header.Get("X-Share-Passcode") != ""}
			traceMu.Lock()
			file, err := os.OpenFile(filepath.Join(absolute, "public-share-requests.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err == nil {
				err = json.NewEncoder(file).Encode(event)
				_ = file.Close()
			}
			traceMu.Unlock()
			if err != nil {
				t.Error("private public-request observation failed")
			}
		}
		// Opt-in private capability handoff to an actual Agent CLI. The real
		// handler executes once; neither the token nor the password is logged.
		if captureEnrollment && r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/api/frp/devices/") && strings.HasSuffix(r.URL.Path, "/enrollment") {
			receipt := httptest.NewRecorder()
			f.router.ServeHTTP(receipt, r)
			if receipt.Code == http.StatusCreated {
				name := filepath.Join(absolute, fmt.Sprintf("enrollment-receipt-%d.json", time.Now().UnixNano()))
				file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					t.Error("private enrollment handoff could not be created")
				} else {
					if _, err := file.Write(receipt.Body.Bytes()); err != nil {
						t.Error("private enrollment handoff could not be written")
					}
					if err := file.Close(); err != nil {
						t.Error("private enrollment handoff could not be closed")
					}
				}
			}
			copyNativeReceipt(w, receipt)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/download") {
			if _, err := os.Stat(filepath.Join(absolute, "trace-downloads")); err == nil {
				observed := &nativeUIResponseWriter{ResponseWriter: w}
				w = observed
				defer func() {
					traceMu.Lock()
					defer traceMu.Unlock()
					data, err := json.Marshal(map[string]any{"path": nativeUIDownloadPath(r.URL.Path), "range": r.Header.Get("Range"),
						"if_range": r.Header.Get("If-Range"), "status": observed.status, "written_bytes": observed.written,
						"etag": observed.Header().Get("ETag"), "utc": time.Now().UTC().Format(time.RFC3339Nano)})
					if err != nil {
						t.Error(err)
						return
					}
					file, err := os.OpenFile(filepath.Join(absolute, "download-trace.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
					if err != nil {
						t.Error(err)
						return
					}
					if _, err := file.Write(append(data, '\n')); err != nil {
						t.Error(err)
					}
					if err := file.Close(); err != nil {
						t.Error(err)
					}
				}()
			}
		}
		if slow && r.URL.Path == "/api/files/upload/chunk" {
			r.Body = &nativeUIReadCloser{ReadCloser: r.Body, context: r.Context()}
		}
		if slow && strings.HasSuffix(r.URL.Path, "/download") {
			w = &nativeUIWriter{ResponseWriter: w, context: r.Context()}
		}
		if strings.HasSuffix(r.URL.Path, "/download") && os.Remove(filepath.Join(absolute, "interrupt-next-download")) == nil {
			writer := &nativeUIInterruptWriter{ResponseWriter: w, remaining: 5 << 20}
			defer func() {
				data, err := json.Marshal(map[string]any{"path": nativeUIDownloadPath(r.URL.Path), "range": r.Header.Get("Range"),
					"if_range": r.Header.Get("If-Range"), "written_bytes": (5 << 20) - writer.remaining, "interrupted": writer.interrupted})
				if err != nil {
					t.Error(err)
					return
				}
				if err := os.WriteFile(filepath.Join(absolute, "interrupted-download.json"), data, 0600); err != nil {
					t.Error(err)
				}
			}()
			w = writer
		}
		f.router.ServeHTTP(w, r)
	}))
	defer server.Close()
	certificate := filepath.Join(absolute, "server.der")
	if err := os.WriteFile(certificate, server.Certificate().Raw, 0600); err != nil {
		t.Fatal(err)
	}
	var user model.User
	if err := f.db.First(&user, f.aliceID).Error; err != nil {
		t.Fatal(err)
	}
	id := fixturePendingUpload(t, f, f.alice, "Preview.txt", []byte("CloudNest native preview acceptance.\nThis copy came from the real Go backend.\n"))
	seed := completedBlob(t, f, completeUploadRecorder(f, f.alice, id))
	fixtureFolder(t, f, f.alice, "Fixture folder", 0)
	if os.Getenv("CLOUDNEST_NATIVE_UI_FILE_PAGES") == "1" {
		for index := 126; index >= 0; index-- {
			fixtureFolder(t, f, f.alice, fmt.Sprintf("Page-%03d", index), 0)
		}
	}
	versioned := fixtureNativeVersionHistory(t, f, "Version history.txt", []byte("Original native version.\n"), []byte("Replacement native version.\n"))
	if os.Getenv("CLOUDNEST_NATIVE_UI_VERSION_PAGES") == "1" {
		for base := 2; base < 56; base++ {
			f.json(t, "POST", fmt.Sprintf("/api/files/%d/versions/1/restore", versioned.ID), f.alice, map[string]int{"base_version": base}, 200)
		}
	}
	source := filepath.Join(absolute, "Upload from Finder.txt")
	if err := os.WriteFile(source, []byte("Uploaded through the native macOS file panel.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if slow {
		if err := os.WriteFile(filepath.Join(absolute, "Speed acceptance.bin"), bytes.Repeat([]byte{0x6e}, 9*1024*1024+173), 0600); err != nil {
			t.Fatal(err)
		}
	}
	manifest := map[string]any{
		"origin": server.URL, "certificate": certificate, "username": user.Username,
		"password": "disposable-fixture-password", "directory": absolute, "seed_file_id": seed.ID, "upload_source": source,
		"version_file_id": versioned.ID,
	}
	if aiFaultMarker != "" {
		manifest["ai_fault_marker"] = aiFaultMarker
	}
	if auditSeed != nil {
		var peer model.User
		if err := f.db.First(&peer, f.bobID).Error; err != nil {
			t.Fatal(err)
		}
		manifest["audit_action"] = auditSeed.Action
		manifest["audit_peer_username"] = peer.Username
		manifest["audit_owner_id"], manifest["audit_peer_id"] = f.aliceID, f.bobID
		manifest["audit_first_owner_id"] = auditSeed.OwnerIDs[len(auditSeed.OwnerIDs)-1]
	}
	if os.Getenv("CLOUDNEST_NATIVE_UI_PHOTOS") == "1" {
		media := seedNativeMedia(t, f)
		var peer model.User
		if err := f.db.First(&peer, f.bobID).Error; err != nil {
			t.Fatal(err)
		}
		manifest["photo_image_id"], manifest["photo_video_id"], manifest["photo_static_id"], manifest["photo_private_id"] = media.Image.ID, media.Video.ID, media.Static.ID, media.Private.ID
		manifest["photo_image_sha256"], manifest["photo_video_sha256"], manifest["photo_static_sha256"] = media.ImageHash, media.VideoHash, media.StaticHash
		manifest["photo_peer_username"], manifest["photo_peer_id"] = peer.Username, peer.ID
		manifest["photo_generator"] = media.Generator
	}
	if os.Getenv("CLOUDNEST_NATIVE_UI_SEARCH_PAGES") == "1" {
		seedNativeUISearchPages(t, f, manifest)
	}
	if os.Getenv("CLOUDNEST_NATIVE_UI_SETTINGS") == "1" {
		var peer model.User
		if err := f.db.First(&peer, f.bobID).Error; err != nil {
			t.Fatal(err)
		}
		manifest["settings_peer_username"] = peer.Username
	}
	var runtimeCleanup func()
	defer func() {
		if runtimeCleanup != nil {
			runtimeCleanup()
		}
	}()
	if os.Getenv("CLOUDNEST_NATIVE_UI_FRP_AGENT") == "1" {
		if nativeUIFRPAgentSetup == nil {
			t.Fatal("live Agent UI requires --go-tags integration,frpnative")
		}
		nativeUIFRPAgentSetup(t, f, server, absolute, manifest, &runtimeCleanup)
	} else if os.Getenv("CLOUDNEST_NATIVE_UI_FRP") == "1" {
		seed := fixtureNativeFRP(t, f)
		f.router = fixtureRouter(app.NewContainer(f.cfg, f.db, f.rdb).NewRouter())
		manifest["frp_device_id"] = seed.Devices[0]
		manifest["frp_mapping_id"] = seed.Mapping.ID
		manifest["frp_config_id"] = seed.Config.ID
		manifest["frp_command_id"] = seed.Command.ID
	}
	if os.Getenv("CLOUDNEST_NATIVE_UI_WORKSPACES") == "1" {
		var peer model.User
		if err := f.db.First(&peer, f.bobID).Error; err != nil {
			t.Fatal(err)
		}
		legacy := model.Workspace{Name: "Legacy UI workspace", OwnerID: user.ID}
		if err := f.db.Create(&legacy).Error; err != nil {
			t.Fatal(err)
		}
		if err := f.db.Create(&model.WorkspaceUser{WorkspaceID: legacy.ID, UserID: user.ID, Role: "owner"}).Error; err != nil {
			t.Fatal(err)
		}
		var private struct{ Item model.Workspace }
		decode(t, f.json(t, "POST", "/api/workspaces", f.bob, map[string]string{"name": "Peer private workspace"}, 200), &private)
		third := model.User{Username: fmt.Sprintf("native-ui-colleague-%d", user.ID), Password: user.Password, Status: 1}
		if err := f.db.Create(&third).Error; err != nil {
			t.Fatal(err)
		}
		manifest["workspace_peer_username"], manifest["workspace_peer_id"] = peer.Username, peer.ID
		manifest["workspace_third_username"], manifest["workspace_third_id"] = third.Username, third.ID
		manifest["workspace_legacy_id"], manifest["workspace_peer_private_id"] = legacy.ID, private.Item.ID
	}
	if aiLive {
		content := "数据库迁移方案：MySQL 升级前先备份，并验证迁移后的数据一致性。迁移失败时回滚到已验证的备份。"
		file := f.upload(t, f.alice, "Project Atlas.md", []byte(content))
		f.upload(t, f.bob, "Private Atlas.md", []byte(content))
		if corpus := os.Getenv("CLOUDNEST_NATIVE_UI_FINAL_CORPUS"); corpus != "" {
			info, err := os.Lstat(corpus)
			if !filepath.IsAbs(corpus) || err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
				t.Fatal("final corpus requires a private absolute directory")
			}
			// The committed prior acceptance fixes the input hashes; filenames
			// carry no scene labels. Original metadata removal and synthetic
			// camera dates are documented in that receipt, never inferred.
			raw, err := os.ReadFile("../../docs/delivery/data/native-acceptance-20261204.json")
			if err != nil {
				t.Fatal(err)
			}
			var receipt struct {
				Session struct {
					Inputs []struct {
						Name   string `json:"name"`
						Bytes  int64  `json:"bytes"`
						SHA256 string `json:"upload_sha256"`
					} `json:"calendar_fixture_provenance"`
				} `json:"second_session"`
			}
			if err := json.Unmarshal(raw, &receipt); err != nil || len(receipt.Session.Inputs) != 4 {
				t.Fatal("four fixed natural-photo inputs required", err)
			}
			seen := map[string]bool{}
			for _, input := range receipt.Session.Inputs {
				switch input.Name {
				case "Scene A.png", "Scene B.png", "Scene C.png", "Scene D.png":
				default:
					t.Fatal("invalid fixed photo name")
				}
				if seen[input.Name] {
					t.Fatal("invalid fixed photo name")
				}
				seen[input.Name] = true
				body, err := os.ReadFile(filepath.Join(corpus, input.Name))
				if err != nil || int64(len(body)) != input.Bytes || fmt.Sprintf("%x", sha256.Sum256(body)) != input.SHA256 {
					t.Fatal("natural-photo input hash changed", input.Name, err)
				}
				f.upload(t, f.alice, input.Name, body)
			}
			invoice, err := os.ReadFile("testdata/images/invoice-synthetic.png")
			if err != nil {
				t.Fatal(err)
			}
			f.upload(t, f.alice, "Receipt scan.png", invoice)
			f.upload(t, f.alice, "Node configuration.toml", []byte("# Synthetic non-secret configuration\nserverAddr = \"192.0.2.42\"\nserverPort = 17000\n"))
			manifest["ai_corpus_receipt_sha256"] = fmt.Sprintf("%x", sha256.Sum256(raw))
		}
		worker := textWorkerWithVision(t, f, f.cfg.AIOllamaBaseURL, f.cfg.AIOCRModel)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		for {
			worked, err := worker.Step(ctx)
			var failure *indexqueue.Failure
			if err != nil && !(worked && errors.As(err, &failure) && failure.Code == "unsupported_type" && !failure.Retryable) {
				var failed []struct {
					FileID   int64  `json:"file_id"`
					Filename string `json:"filename"`
					Status   string `json:"status"`
					Code     string `json:"error_code" gorm:"column:error_code"`
					Size     int64  `json:"size"`
				}
				if queryErr := f.db.Table("ai_index_job j").Joins("JOIN file f ON f.id=j.file_id").
					Select("j.file_id,f.filename,j.status,j.error_code,f.size").Where("j.status IN ?", []string{"failed", "retry"}).Scan(&failed).Error; queryErr == nil {
					data, _ := json.MarshalIndent(failed, "", "  ")
					if writeErr := os.WriteFile(filepath.Join(absolute, "ai-initial-index-failure.json"), data, 0600); writeErr != nil {
						t.Error("cannot preserve initial index failure metadata", writeErr)
					}
					t.Logf("Initial index failures (synthetic fixture only): %+v", failed)
				}
				t.Fatal("real UI model indexing required", err)
			}
			if !worked {
				break
			}
		}
		// Mixed media includes a real MOV for Live Photo playback. It must keep
		// its explicit unsupported terminal state; every other seeded file is a
		// supported text/image and must have actual published model output.
		var initialFiles []model.File
		if err := f.db.Where("is_folder=0 AND is_deleted=0").Order("id").Find(&initialFiles).Error; err != nil {
			t.Fatal(err)
		}
		var indexed, unsupported int
		var initialIndexes []model.AIIndexDocument
		for _, seeded := range initialFiles {
			job := readIndex(t, f, seeded.ID)
			var documents, chunks int64
			if err := f.db.Model(&model.AIIndexDocument{}).Where("file_id=?", seeded.ID).Count(&documents).Error; err != nil {
				t.Fatal(err)
			}
			if err := f.db.Model(&model.AIIndexChunk{}).Where("file_id=?", seeded.ID).Count(&chunks).Error; err != nil {
				t.Fatal(err)
			}
			if strings.EqualFold(filepath.Ext(seeded.Filename), ".mov") {
				if job.Status != "failed" || job.ErrorCode != "unsupported_type" || documents != 0 || chunks != 0 {
					t.Fatal("MOV indexing must fail explicitly without publishing results", seeded.ID, job.Status, job.ErrorCode)
				}
				unsupported++
				continue
			}
			if job.Status != "done" || job.ErrorCode != "" || documents != 1 || chunks == 0 {
				t.Fatal("supported UI seed was not indexed", seeded.ID, job.Status, job.ErrorCode, documents, chunks)
			}
			var document model.AIIndexDocument
			if err := f.db.First(&document, "file_id=?", seeded.ID).Error; err != nil {
				t.Fatal(err)
			}
			if document.Generation != job.Generation || document.SourceHash != job.SourceHash || document.EmbeddingModel != f.cfg.AIEmbeddingModel || len(document.ModelDigest) != 64 || int64(document.ChunkCount) != chunks {
				t.Fatal("UI seed index provenance mismatch", seeded.ID)
			}
			if document.ExtractionKind == "image" && (document.VisionModel != f.cfg.AIOCRModel || len(document.VisionDigest) != 64 || document.VisualDescription == "") {
				t.Fatal("UI image seed lacks actual vision output", seeded.ID)
			}
			indexed++
			initialIndexes = append(initialIndexes, document)
		}
		manifest["ai_initial_index_documents"] = initialIndexes
		manifest["ai_initial_indexed_count"], manifest["ai_initial_unsupported_count"] = indexed, unsupported
		t.Logf("Initial real model indexing verified: %d supported files published; %d MOV files explicitly unsupported", indexed, unsupported)
		done := make(chan struct{})
		go func() { defer close(done); worker.Run(ctx) }()
		defer func() { cancel(); <-done }()
		manifest["ai_file_id"] = file.ID
		manifest["ai_model"] = f.cfg.AIEmbeddingModel
		manifest["ai_vision_model"] = f.cfg.AIOCRModel
		manifest["ai_generation_model"] = f.cfg.AIOllamaModel
		manifest["ai_timeout_seconds"] = f.cfg.AITimeoutSec
	}
	if os.Getenv("CLOUDNEST_NATIVE_UI_PERMISSION_ADMIN") == "1" {
		admin := model.Role{RoleName: "admin"}
		if err := f.db.Where("role_name = ?", "admin").FirstOrCreate(&admin).Error; err != nil {
			t.Fatal(err)
		}
		if err := f.db.Create(&model.UserRole{UserID: f.bobID, RoleID: admin.ID}).Error; err != nil {
			t.Fatal(err)
		}
		var operator model.User
		if err := f.db.First(&operator, f.bobID).Error; err != nil {
			t.Fatal(err)
		}
		manifest["permission_admin_username"] = operator.Username
		manifest["permission_user_id"] = user.ID
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(absolute, "fixture.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("Native UI fixture ready: %s", filepath.Join(absolute, "fixture.json"))
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	// Full manual delivery demonstration spans several separately authenticated
	// views. This is fixture lifetime only, not any HTTP/model/lease deadline.
	timeout := time.NewTimer(45 * time.Minute)
	defer timeout.Stop()
	for {
		select {
		case <-ticker.C:
			if _, err := os.Stat(filepath.Join(absolute, "stop")); err == nil {
				return
			}
		case <-timeout.C:
			t.Fatal("native UI fixture expired; all services will stop")
		case <-t.Context().Done():
			return
		}
	}
}

// Never persist a share capability when generic download tracing is enabled.
func nativeUIDownloadPath(path string) string {
	if strings.HasPrefix(path, "/api/public/shares/") {
		return "/api/public/shares/:code/download"
	}
	return path
}

// Pace only this disposable fixture. Charge one delay per 64 KiB per
// direction, even if multipart parsing or the transport splits the reads.
type nativeUIPacer struct{ remaining int }

func (p *nativeUIPacer) allowance(ctx context.Context, size int) (int, error) {
	if err := ctx.Err(); err != nil || size == 0 {
		return 0, err
	}
	if p.remaining == 0 {
		select {
		case <-time.After(50 * time.Millisecond):
			p.remaining = 64 << 10
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	return min(size, p.remaining), nil
}

type nativeUIReadCloser struct {
	io.ReadCloser
	context context.Context
	pace    nativeUIPacer
}

func (r *nativeUIReadCloser) Read(p []byte) (int, error) {
	count, err := r.pace.allowance(r.context, len(p))
	if err != nil || count == 0 {
		return 0, err
	}
	n, err := r.ReadCloser.Read(p[:count])
	r.pace.remaining -= n
	return n, err
}

type nativeUIWriter struct {
	http.ResponseWriter
	context context.Context
	pace    nativeUIPacer
}

func (w *nativeUIWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *nativeUIWriter) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		count, err := w.pace.allowance(w.context, len(p))
		if err != nil {
			return total, err
		}

		n, err := w.ResponseWriter.Write(p[:count])
		w.pace.remaining -= n
		total += n
		p = p[n:]
		http.NewResponseController(w.ResponseWriter).Flush()
		if err != nil {
			return total, err
		}
		if n != count {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}
