// Package duckdb owns the DuckDB persistence boundary, including driver
// registration. Importing this package is sufficient for storage consumers to
// open the "duckdb" database/sql driver.
package duckdb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"sync"

	duckdbdriver "github.com/duckdb/duckdb-go/v2"
)

var ErrEncryptionKeyMismatch = errors.New("database encryption key mismatch")

// OpenEncrypted opens and verifies an encrypted database. The caller must close it.
func OpenEncrypted(path, keyHex string) (*sql.DB, error) {
	db, _, err := openEncrypted(path, keyHex)
	return db, err
}

// OpenEncryptedWithBackup opens two single-connection pools on the same DuckDB
// instance. Close the backup pool before the primary pool, which owns the instance.
func OpenEncryptedWithBackup(path, keyHex string) (db, backupDB *sql.DB, err error) {
	db, connector, err := openEncrypted(path, keyHex)
	if err != nil {
		return nil, nil, err
	}
	// Only expose Connect and Driver to sql.OpenDB. Closing the backup pool
	// releases its own connections without closing the shared native instance.
	backupDB = singleConnectionPool(struct{ driver.Connector }{connector})
	return db, backupDB, nil
}

func singleConnectionPool(connector driver.Connector) *sql.DB {
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db
}

func openEncrypted(path, keyHex string) (*sql.DB, driver.Connector, error) {
	attachSQL := fmt.Sprintf("ATTACH IF NOT EXISTS '%s' AS vault (ENCRYPTION_KEY '%s')",
		strings.ReplaceAll(path, "'", "''"), keyHex)
	var attachOnce sync.Once
	var attachErr error
	connector, err := duckdbdriver.NewConnector("", func(conn driver.ExecerContext) error {
		// ATTACH is instance-wide. USE must run on each physical connection,
		// including replacements after a cancelled transaction.
		attachOnce.Do(func() { attachErr = attachEncryptedCatalog(conn, attachSQL) })
		if attachErr != nil {
			return attachErr
		}
		if _, err := conn.ExecContext(context.Background(), "USE vault", nil); err != nil {
			return fmt.Errorf("USE vault: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("open DuckDB connector: %w", err)
	}
	db := singleConnectionPool(connector)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	return db, connector, nil
}

func attachEncryptedCatalog(conn driver.ExecerContext, attachSQL string) error {
	// 加密写入要求 httpfs 的 OpenSSL provider；首次启动先完成官方签名
	// 扩展安装和加载，避免依赖 ATTACH 的隐式自动加载。缓存命中不下载。
	for _, query := range []string{"INSTALL httpfs FROM core", "LOAD httpfs"} {
		if _, err := conn.ExecContext(context.Background(), query, nil); err != nil {
			return fmt.Errorf("初始化 DuckDB 安全加密提供程序失败: %w", err)
		}
	}
	if _, err := conn.ExecContext(context.Background(), attachSQL, nil); err != nil {
		// Match only DuckDB's specific wrong-key diagnostic. Locks, permissions,
		// and corruption can also cause an attachment to fail.
		var databaseErr *duckdbdriver.Error
		if errors.As(err, &databaseErr) && databaseErr.Type == duckdbdriver.ErrorTypeInvalidInput &&
			databaseErr.Msg == "Invalid Input Error: Wrong encryption key used to open the database file" {
			return fmt.Errorf("%w: %w", ErrEncryptionKeyMismatch, err)
		}
		return fmt.Errorf("ATTACH with ENCRYPTION_KEY: %w", err)
	}
	return nil
}
