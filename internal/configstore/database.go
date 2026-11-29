// Package configstore 加载本地数据库 JSON 配置，并转换为 persistence.Config。
// 与 modelconfig 分离，避免模型配置与持久化配置互相污染。
package configstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/persistence"
)

// Database 对应 persistence-config JSON：可直接给 DSN，或对 MySQL/MariaDB 拆字段拼 DSN。
type Database struct {
	Driver   string `json:"engine"`
	DSN      string `json:"dsn"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// LoadDatabase 读取并校验数据库配置文件。
func LoadDatabase(path string) (Database, error) {
	if strings.TrimSpace(path) == "" {
		return Database{}, errors.New("database config path is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Database{}, fmt.Errorf("read database config: %w", err)
	}
	var config Database
	if err := json.Unmarshal(data, &config); err != nil {
		return Database{}, fmt.Errorf("decode database config: %w", err)
	}
	config.Driver = strings.ToLower(strings.TrimSpace(config.Driver))
	if config.Driver == "" {
		return Database{}, errors.New("database engine is required")
	}
	return config, nil
}

// PersistenceConfig 将本地 JSON 映射为 persistence.Open 可用的配置。
func (d Database) PersistenceConfig() (persistence.Config, error) {
	driver := persistence.Driver(d.Driver)
	dsn := strings.TrimSpace(d.DSN)
	switch driver {
	case persistence.DriverMariaDB, persistence.DriverMySQL:
		if dsn == "" {
			if d.Host == "" || d.Port <= 0 || d.Database == "" || d.User == "" {
				return persistence.Config{}, errors.New("host, port, database and user are required")
			}
			mysqlConfig := mysqlDriver.NewConfig()
			mysqlConfig.User = d.User
			mysqlConfig.Passwd = d.Password
			mysqlConfig.Net = "tcp"
			mysqlConfig.Addr = d.Host + ":" + strconv.Itoa(d.Port)
			mysqlConfig.DBName = d.Database
			mysqlConfig.Params = map[string]string{
				"charset": "utf8mb4",
			}
			dsn = mysqlConfig.FormatDSN()
		}
		return persistence.Config{
			Driver: driver, DSN: dsn, MaxOpenConns: 20, MaxIdleConns: 5,
		}, nil
	case persistence.DriverPostgres:
		if dsn == "" {
			return persistence.Config{}, errors.New("PostgreSQL DSN is required")
		}
		return persistence.Config{Driver: driver, DSN: dsn, MaxOpenConns: 20, MaxIdleConns: 5}, nil
	case persistence.DriverSQLite:
		if dsn == "" {
			return persistence.Config{}, errors.New("SQLite DSN is required")
		}
		return persistence.Config{Driver: driver, DSN: dsn, MaxOpenConns: 1, MaxIdleConns: 1}, nil
	default:
		return persistence.Config{}, fmt.Errorf("unsupported database engine %q", d.Driver)
	}
}
