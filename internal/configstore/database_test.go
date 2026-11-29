package configstore

import (
	"strings"
	"testing"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/persistence"
)

func TestMariaDBPersistenceConfig(t *testing.T) {
	config, err := (Database{
		Driver: "mariadb", Host: "127.0.0.1", Port: 3306,
		Database: "agent_control_plane", User: "agent_app", Password: "secret",
	}).PersistenceConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Driver != persistence.DriverMariaDB {
		t.Fatalf("driver = %q", config.Driver)
	}
	if !strings.Contains(config.DSN, "agent_app:secret@tcp(127.0.0.1:3306)/agent_control_plane") {
		t.Fatal("unexpected MariaDB DSN")
	}
}

func TestPostgresAndSQLiteRequireDSN(t *testing.T) {
	if _, err := (Database{Driver: "postgres"}).PersistenceConfig(); err == nil {
		t.Fatal("expected PostgreSQL DSN error")
	}
	if _, err := (Database{Driver: "sqlite"}).PersistenceConfig(); err == nil {
		t.Fatal("expected SQLite DSN error")
	}
}
