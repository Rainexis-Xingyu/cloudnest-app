//go:build integration && (legacyupgrade || originalupgrade)

package integration

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"cloudenest_go/internal/config"
	"cloudenest_go/internal/store"
	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

func legacyUpgradeSchemaSnapshot(t *testing.T, db *gorm.DB) []byte {
	t.Helper()
	report, err := store.AuditSchema(t.Context(), db)
	if err != nil || !report.Stable {
		t.Fatal("production schema audit failed", err)
	}
	raw, err := json.Marshal(report.Groups)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func legacyUpgradeSQLCommand(t *testing.T, cfg config.Config, program string, args ...string) *exec.Cmd {
	t.Helper()
	parsed, err := mysqldriver.ParseDSN(cfg.MySQLDSN)
	if err != nil {
		t.Fatal(err)
	}
	host, port, err := net.SplitHostPort(parsed.Addr)
	if err != nil || os.Getenv("CLOUDNEST_TEST_DISPOSABLE") != "1" || parsed.Net != "tcp" || host != "127.0.0.1" || parsed.DBName != "cloudnest_test" || parsed.User != "cloudnest_test" || parsed.Passwd != "cloudnest-disposable-test" {
		t.Fatal("refusing SQL backup/restore outside the disposable fixture")
	}
	if _, err := strconv.Atoi(port); err != nil {
		t.Fatal(err)
	}
	var command *exec.Cmd
	// --no-defaults still reads .mylogin.cnf, while --no-login-paths is not
	// supported by the MySQL8.0 client. Override the documented login-file path
	// with an absent path in a fresh private directory on both client versions.
	loginFile := filepath.Join(t.TempDir(), "absent.mylogin.cnf")
	if container := os.Getenv("CLOUDNEST_TEST_MYSQL_CONTAINER"); container != "" {
		if len(container) != 64 {
			t.Fatal("expected the full disposable container ID")
		}
		for _, r := range container {
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
				t.Fatal("invalid disposable container ID")
			}
		}
		label, err := exec.CommandContext(t.Context(), "docker", "inspect", "--format", `{{index .Config.Labels "cloudnest.test"}}`, container).Output()
		if err != nil || !bytes.Equal(bytes.TrimSpace(label), []byte("true")) {
			t.Fatal("SQL client requires a disposable-labelled container")
		}
		mapping, err := exec.CommandContext(t.Context(), "docker", "port", container, "3306/tcp").Output()
		if err != nil || string(bytes.TrimSpace(mapping)) != parsed.Addr {
			t.Fatal("SQL container does not match guarded DSN")
		}
		base := []string{"exec", "-i", "-e", "MYSQL_PWD=" + parsed.Passwd, "-e", "MYSQL_TEST_LOGIN_FILE=" + loginFile, container, program, "--no-defaults", "--protocol=TCP", "--host=127.0.0.1", "--port=3306", "--user=" + parsed.User}
		command = exec.CommandContext(t.Context(), "docker", append(base, args...)...)
	} else {
		binary := program
		prefix := os.Getenv("CLOUDNEST_TEST_MYSQL_CLIENT_PREFIX")
		if prefix == "" {
			prefix = os.Getenv("CLOUDNEST_TEST_MYSQL_PREFIX")
		}
		if prefix != "" {
			binary = filepath.Join(prefix, "bin", program)
		}
		base := []string{"--no-defaults", "--protocol=TCP", "--host=" + host, "--port=" + port, "--user=" + parsed.User}
		command = exec.CommandContext(t.Context(), binary, append(base, args...)...)
		command.Env = []string{"PATH=" + os.Getenv("PATH"), "MYSQL_PWD=" + parsed.Passwd, "MYSQL_TEST_LOGIN_FILE=" + loginFile}
	}
	return command
}

func legacyUpgradeDump(t *testing.T, cfg config.Config, destination string) {
	t.Helper()
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	command := legacyUpgradeSQLCommand(t, cfg, "mysqldump", "--single-transaction", "--quick", "--no-tablespaces", "--set-gtid-purged=OFF", "--routines", "--events", "--triggers", "--column-statistics=0", "--add-drop-database", "--databases", "cloudnest_test")
	command.Stdout = out
	var diagnostic bytes.Buffer
	command.Stderr = &diagnostic
	if err := command.Run(); err != nil {
		t.Fatalf("private mysqldump failed: %v %s", err, diagnostic.String())
	}
	if err := out.Sync(); err != nil {
		t.Fatal(err)
	}
}

func legacyUpgradeRestore(t *testing.T, cfg config.Config, source string, expected [32]byte) error {
	t.Helper()
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return fmt.Errorf("unsupported SQL backup")
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(in, (64<<20)+1))
	if err != nil {
		return err
	}
	if n != info.Size() || !bytes.Equal(hash.Sum(nil), expected[:]) {
		return fmt.Errorf("SQL backup digest mismatch")
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return err
	}
	command := legacyUpgradeSQLCommand(t, cfg, "mysql", "--binary-mode=1", "--default-character-set=utf8mb4")
	command.Stdin = in
	if diagnostic, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("private SQL restore failed: %v %s", err, diagnostic)
	}
	return nil
}
