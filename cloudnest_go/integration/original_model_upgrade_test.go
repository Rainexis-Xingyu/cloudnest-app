//go:build integration && originalupgrade

package integration

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"cloudenest_go/internal/app"
	"cloudenest_go/internal/store"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

func TestOriginalModelInitializerUpgrade(t *testing.T) {
	cfg := disposableConfig(t)
	oldBinary, manifestPath := os.Getenv("CLOUDNEST_TEST_ORIGINAL_BINARY"), os.Getenv("CLOUDNEST_TEST_ORIGINAL_MANIFEST")
	if !filepath.IsAbs(oldBinary) || !filepath.IsAbs(manifestPath) {
		t.Fatal("run scripts/test-original-model-upgrade.sh")
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil || len(raw) > 64<<10 {
		t.Fatal("invalid original fixture manifest", err)
	}
	var manifest struct {
		Commit         string `json:"before_commit"`
		ArchiveSHA     string `json:"before_archive_sha256"`
		BinarySHA      string `json:"before_binary_sha256"`
		InitializerSHA string `json:"original_initializer_sha256"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Commit != "cbad48baded392fd214150545c5ef861cecc030d" || manifest.ArchiveSHA != "a0873005501b35c63ecc77cc9fc5228eb7cc2c24917d9e77dc23fcaf77f0a5a2" || manifest.InitializerSHA != "7a5e687f678cc1118ba73cb3091b5047b815737d53f10c713991aa60b3610cac" {
		t.Fatal("original source provenance mismatch")
	}
	binaryHash := func(path string) string {
		t.Helper()
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		digest := sha256.New()
		if _, err := io.Copy(digest, file); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%x", digest.Sum(nil))
	}
	if binaryHash(oldBinary) != manifest.BinarySHA {
		t.Fatal("original initializer binary changed")
	}
	db, err := store.NewMySQL(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var count int64
	if err := db.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()").Scan(&count).Error; err != nil || count != 0 {
		t.Fatal("original initializer requires a new empty guarded database", err)
	}
	work := t.TempDir()
	old := exec.CommandContext(t.Context(), oldBinary)
	old.Dir = work
	old.Env = []string{"MYSQL_DSN=" + cfg.MySQLDSN, "CLOUDNEST_TEST_DISPOSABLE=1"}
	if output, err := old.CombinedOutput(); err != nil {
		t.Fatalf("actual original initializer failed: %v %s", err, output)
	}
	if err := db.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()").Scan(&count).Error; err != nil || count != 21 {
		t.Fatal("not the original 21-table schema", count, err)
	}
	if err := db.Table("user").Count(&count).Error; err != nil || count != 0 {
		t.Fatal("original default administrator was executed", err)
	}
	emptyBackup := filepath.Join(work, "empty.sql")
	legacyUpgradeDump(t, cfg, emptyBackup)
	empty, err := os.ReadFile(emptyBackup)
	if err != nil {
		t.Fatal(err)
	}
	const password = "original-upgrade-fixture-password-2026"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1001, 1002} {
		if err := db.Exec("INSERT INTO user(id,username,password,status) VALUES(?,?,?,1)", id, fmt.Sprintf("original-%d", id), string(hash)).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, query := range []string{
		"INSERT INTO role(id,role_name) VALUES(1001,'original-reader')",
		"INSERT INTO user_role(user_id,role_id) VALUES(1001,1001)",
		"INSERT INTO user_path_permission(user_id,path,method) VALUES(1001,'/api/files/*','GET')",
		"INSERT INTO workspace(id,name,owner_id) VALUES(1001,'original-space',1001)",
		"INSERT INTO workspace_user(workspace_id,user_id,role) VALUES(1001,1002,'viewer')",
	} {
		if err := db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Original APIs lacked a safe fixture contract. These rows/bytes are explicit
	// test setup in the actual old schema, not claims of old HTTP operations.
	payload := []byte("original initializer retained private file bytes")
	storageDir := filepath.Join(cfg.DataDir, "storage")
	if err := os.MkdirAll(storageDir, 0700); err != nil {
		t.Fatal(err)
	}
	storedPath := filepath.Join(storageDir, "original-retained.bin")
	if err := os.WriteFile(storedPath, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO storage(id,file_hash,file_path,file_size) VALUES(1001,?,?,?)", fmt.Sprintf("%x", sha256.Sum256(payload)), storedPath, len(payload)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO file(id,user_id,filename,storage_id,size,workspace_id,current_version) VALUES(1001,1001,'original-retained.txt',1001,?,1001,1)", len(payload)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO file_version(file_id,version,storage_id,size,create_user,comment) VALUES(1001,1,1001,?,1001,'original history')", len(payload)).Error; err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(t.TempDir(), "cloudnest")
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-race", "-trimpath", "-buildvcs=false", "-o", current, "../cmd/server").CombinedOutput(); err != nil {
		t.Fatalf("build production CLI: %v %s", err, output)
	}
	invoke := func(kind string, input []byte) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), current, kind)
		cmd.Dir = work
		cmd.Env = []string{"MYSQL_DSN=" + cfg.MySQLDSN}
		if input != nil {
			cmd.Stdin = bytes.NewReader(input)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("production %s failed: %v %s", kind, err, stderr.String())
		}
		return stdout.Bytes()
	}
	// Run against an actual offline dump of the old initializer, including
	// a failed first attempt. Never attempt to reverse MySQL DDL by rollback.
	backup := filepath.Join(work, "before.sql")
	schema := legacyUpgradeSchemaSnapshot(t, db)
	legacyUpgradeDump(t, cfg, backup)
	dump, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(dump)
	restore := func() {
		t.Helper()
		if err := legacyUpgradeRestore(t, cfg, backup, digest); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(schema, legacyUpgradeSchemaSnapshot(t, db)) {
			t.Fatal("restored original schema differs")
		}
		if err := db.Raw("SELECT COUNT(*) FROM file").Scan(&count).Error; err != nil || count != 1 {
			t.Fatal("incorrect restored file count", err)
		}
	}
	restore()
	// The old schema permits this duplicate. On the restored copy, require
	// a read-only finding and refusal, with both records still present.
	if err := db.Exec("INSERT INTO file(id,user_id,filename,storage_id,size,current_version) VALUES(1002,1001,'original-retained.txt',1001,?,1)", len(payload)).Error; err != nil {
		t.Fatal(err)
	}
	invoke("apply-model-migrations", invoke("plan-model-migrations", nil))
	if err := store.MigrateFileNames(t.Context(), db); !errors.Is(err, store.ErrFileNameAuditFindings) {
		t.Fatal("duplicate not detected", err)
	}
	if err := db.Raw("SELECT COUNT(*) FROM file WHERE filename='original-retained.txt'").Scan(&count).Error; err != nil || count != 2 {
		t.Fatal("conflicting records modified", err)
	}
	restore()
	t.Logf("original backup bytes=%d sha256=%x; conflict blocked, both rows retained, restored for clean migration", len(dump), digest)
	plan := invoke("plan-model-migrations", nil)
	if bytes.Contains(plan, hash) || bytes.Contains(plan, payload) {
		t.Fatal("plan disclosed private business data")
	}
	invoke("apply-model-migrations", plan)
	invoke("migrate", invoke("plan-model-migrations", nil))
	invoke("migrate-file-names", nil)
	invoke("migrate-storage-references", nil)
	if err := store.CheckModelMigrationReady(db); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckFileSchema(db); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAgentSchema(db); err != nil {
		t.Fatal(err)
	}
	var retained struct {
		Password    string
		AuthVersion uint64
	}
	if err := db.Raw("SELECT password,auth_version FROM user WHERE id=1001").Scan(&retained).Error; err != nil || retained.Password != string(hash) || retained.AuthVersion != 0 {
		t.Fatal("legacy credentials changed", err)
	}
	if err := db.Raw("SELECT COUNT(*) FROM user").Scan(&count).Error; err != nil || count != 2 {
		t.Fatal("upgrade created an administrator", err)
	}
	if err := db.Raw("SELECT COUNT(*) FROM workspace WHERE id=1001 AND root_file_id IS NULL").Scan(&count).Error; err != nil || count != 1 {
		t.Fatal("upgrade inferred root access", err)
	}
	if err := db.Raw("SELECT COUNT(*) FROM file_version WHERE file_id=1001 AND source_verified=0 AND comment='original history'").Scan(&count).Error; err != nil || count != 1 {
		t.Fatal("upgrade inferred historical provenance", err)
	}
	if err := db.Raw("SELECT COUNT(*) FROM storage WHERE id=1001 AND managed=0 AND file_path=?", storedPath).Scan(&count).Error; err != nil || count != 1 {
		t.Fatal("legacy disk object was adopted or moved", err)
	}
	for _, query := range []string{
		"SELECT COUNT(*) FROM user_role ur JOIN role r ON r.id=ur.role_id WHERE ur.user_id=1001 AND r.id=1001 AND r.role_name='original-reader'",
		"SELECT COUNT(*) FROM user_path_permission WHERE user_id=1001 AND path='/api/files/*' AND method='GET'",
		"SELECT COUNT(*) FROM workspace_user WHERE workspace_id=1001 AND user_id=1002 AND role='viewer'",
	} {
		if err := db.Raw(query).Scan(&count).Error; err != nil || count != 1 {
			t.Fatal("legacy authorization metadata changed", err)
		}
	}
	rdb, err := store.NewRedis(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer rdb.Close()
	f := &fixture{cfg: cfg, db: db, rdb: rdb, router: fixtureRouter(app.NewContainer(cfg, db, rdb).NewRouter()), remoteAddr: "[2001:db8:1::888]:12345"}
	login := func(id int64) string {
		t.Helper()
		var out struct {
			Token string `json:"token"`
		}
		decode(t, f.json(t, "POST", "/api/auth/login", "", map[string]any{"username": fmt.Sprintf("original-%d", id), "password": password}, 200), &out)
		if out.Token == "" {
			t.Fatal("missing legacy account login")
		}
		return out.Token
	}
	owner, member := login(1001), login(1002)
	f.json(t, "GET", "/api/auth/me", owner, nil, 200)
	for _, path := range []string{"/api/files/1001/download", "/api/files/1001/versions/1/download"} {
		response := f.request(t, "GET", path, owner, "", nil, 200)
		if !bytes.Equal(response.Body.Bytes(), payload) {
			t.Fatal("legacy file bytes changed")
		}
		f.request(t, "GET", path, member, "", nil, 403)
	}
	f.json(t, "POST", "/api/files/upload/init", owner, map[string]any{"filename": "blocked.txt", "total_size": 1, "chunk_size": 1, "total_chunks": 1}, 403)
	f.json(t, "POST", "/api/admin/users", owner, map[string]any{"username": "must-not-create", "password": password}, 403)
	f.upload(t, member, "new-after-original.txt", []byte("new protocol after actual original initializer"))
	if bytesOnDisk, err := os.ReadFile(storedPath); err != nil || !bytes.Equal(bytesOnDisk, payload) {
		t.Fatal("legacy disk bytes changed", err)
	}
	// A real Redis entry survives a deploy. Key rotation must invalidate the
	// old signature even if the key was not evicted from the session store.
	legacy, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"user_id": 1001, "username": "original-1001", "sub": "1001", "exp": time.Now().Add(time.Hour).Unix()}).SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	if err := rdb.Set(t.Context(), "auth:token:"+legacy, 1001, time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	f.json(t, "GET", "/api/auth/me", legacy, nil, 200)
	cfg.JWTSecret = "fixture-rotated-secret-not-an-actual-deployment-key"
	f.router = fixtureRouter(app.NewContainer(cfg, db, rdb).NewRouter())
	for _, token := range []string{owner, legacy, member} {
		f.json(t, "GET", "/api/auth/me", token, nil, 401)
	}
	a, b, other := login(1001), login(1001), login(1002)
	if a == b {
		t.Fatal("same login session")
	}
	f.json(t, "POST", "/api/auth/logout-all", a, nil, 200)
	for _, token := range []string{a, b} {
		f.json(t, "GET", "/api/auth/me", token, nil, 401)
	}
	f.json(t, "GET", "/api/auth/me", other, nil, 200)
	if err := db.Exec("UPDATE user SET status=0 WHERE id=1002").Error; err != nil {
		t.Fatal(err)
	}
	f.json(t, "GET", "/api/auth/me", other, nil, 401)
	f.json(t, "POST", "/api/auth/login", "", map[string]string{"username": "original-1002", "password": password}, 403)
	restore()
	if err := store.CheckFileSchema(db); err == nil {
		t.Fatal("old schema accepted after recovery")
	}
	if err := db.Raw("SELECT COUNT(*) FROM user WHERE id IN(1001,1002) AND status=1 AND password=?", string(hash)).Scan(&count).Error; err != nil || count != 2 {
		t.Fatal("old accounts not recovered", err)
	}
	if err := db.Raw("SELECT COUNT(*) FROM file_version WHERE file_id=1001 AND version=1 AND storage_id=1001").Scan(&count).Error; err != nil || count != 1 {
		t.Fatal("version not recovered", err)
	}
	t.Log("legacy session rotation, concurrent logins, logout-all, disabled account and original SQL restore passed")
	// Restore the originally empty copy separately for the one-time admin
	// bootstrap test. Do not clear user tables or supply passwords on argv.
	if err := legacyUpgradeRestore(t, cfg, emptyBackup, sha256.Sum256(empty)); err != nil {
		t.Fatal(err)
	}
	invoke("apply-model-migrations", invoke("plan-model-migrations", nil))
	const injected = "bootstrap-stdin-disposable-fixture"
	const stale = "stale-fixture-environment-secret"
	bootstrap := func(input string, success bool) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), current, "bootstrap-admin", "--stdin")
		cmd.Dir = work
		cmd.Env = []string{"MYSQL_DSN=" + cfg.MySQLDSN, "JWT_SECRET=" + cfg.JWTSecret, "CLOUDNEST_BOOTSTRAP_PASSWORD=" + stale}
		cmd.Stdin = bytes.NewBufferString(input)
		out, err := cmd.CombinedOutput()
		if (err == nil) != success || bytes.Contains(out, []byte(injected)) || bytes.Contains(out, []byte(stale)) {
			t.Fatal("private bootstrap status or disclosure", err)
		}
	}
	bootstrap("", false)
	bootstrap(injected+"\n", true)
	bootstrap(injected+"\n", false)
	var saved string
	if err := db.Raw("SELECT password FROM user WHERE username='admin'").Scan(&saved).Error; err != nil || bcrypt.CompareHashAndPassword([]byte(saved), []byte(injected)) != nil {
		t.Fatal("private bootstrap credential mismatch")
	}
	restore()
	t.Log("private bootstrap passed; empty input never fell back to environment, replay refused, original accounts restored")
	t.Logf("actual original initializer %s archive=%s binary=%s; new_binary=%s; production plan/apply, retained login/roles/permissions/current+version bytes/private legacy workspace and new upload passed", manifest.Commit, manifest.ArchiveSHA, manifest.BinarySHA, binaryHash(current))
}
