package clipvault

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestStartupGateRepairSeparatesPasswordAndConfigFailures(t *testing.T) {
	const password = "恢复配置测试密码-2026"
	tests := []struct {
		name       string
		backup     string
		wrong      bool
		messageKey string
	}{
		{name: "恢复成功"},
		{name: "密码错误", wrong: true, messageKey: "startup_page.err_repair_wrong_password"},
		{name: "备用配置损坏", backup: "null", messageKey: "startup_page.err_repair_config_failed"},
		{name: "备用配置缺失", backup: "missing", messageKey: "startup_page.err_repair_config_failed"},
		{name: "备用配置包含未知字段", backup: "obsolete", messageKey: "startup_page.err_repair_config_failed"},
		{name: "密码错误时不尝试恢复损坏配置", backup: "null", wrong: true, messageKey: "startup_page.err_repair_wrong_password"},
	}
	for _, language := range []string{I18nChinese, I18nEnglish} {
		t.Run(language, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					gate, store := newGateForTest(t)
					gate.mode = startupGateRepairConfig
					if err := gate.i18n.SetLanguage(language); err != nil {
						t.Fatal(err)
					}
					if err := SetRecoveryPassword(gate.dataDir, store.DBKey(), password); err != nil {
						t.Fatal(err)
					}
					cfg := DefaultConfig()
					hash, err := newPasswordHash("独立测试二次密码-2026")
					if err != nil {
						t.Fatal(err)
					}
					cfg.Security.SecondaryPasswordHash = hash
					if err := store.SaveConfig(cfg); err != nil {
						t.Fatal(err)
					}
					var backupBefore string
					if err := store.db.QueryRow(`SELECT CAST(value AS VARCHAR) FROM settings WHERE key = 'config.last_good'`).Scan(&backupBefore); err != nil {
						t.Fatal(err)
					}
					switch tt.backup {
					case "missing":
						_, err = store.db.Exec(`DELETE FROM settings WHERE key = 'config.last_good'`)
					case "obsolete":
						var object map[string]any
						if err := json.Unmarshal([]byte(backupBefore), &object); err != nil {
							t.Fatal(err)
						}
						object["backup"].(map[string]any)["dirBackup"].(map[string]any)["obsoleteFormat"] = "encrypted"
						data, marshalErr := json.Marshal(object)
						if marshalErr != nil {
							t.Fatal(marshalErr)
						}
						backupBefore = string(data)
						_, err = store.db.Exec(`UPDATE settings SET value = ? WHERE key = 'config.last_good'`, backupBefore)
					case "null":
						backupBefore = "null"
						_, err = store.db.Exec(`UPDATE settings SET value = 'null' WHERE key = 'config.last_good'`)
					}
					if err != nil {
						t.Fatal(err)
					}
					if _, err := store.db.Exec(`UPDATE settings SET value = 'null' WHERE key = 'config'`); err != nil {
						t.Fatal(err)
					}
					input := password
					if tt.wrong {
						input = "错误的恢复密码-2026"
					}
					body, err := json.Marshal(map[string]string{"password": input})
					if err != nil {
						t.Fatal(err)
					}
					result := postGateCredentials(t, gate, string(body))
					if tt.messageKey == "" {
						if result.Code != http.StatusOK {
							t.Fatalf("恢复失败：%s", result.Body.String())
						}
						select {
						case <-gate.Done():
						case <-time.After(2 * time.Second):
							t.Fatal("恢复成功后门禁未完成")
						}
						restored, err := store.GetConfig()
						if err != nil || restored.Security.SecondaryPasswordHash != hash || !gate.Success() {
							t.Fatalf("恢复未保留原有安全配置：%v", err)
						}
						return
					}
					var response struct {
						Error struct{ Message string } `json:"error"`
					}
					if err := json.Unmarshal(result.Body.Bytes(), &response); err != nil {
						t.Fatal(err)
					}
					if result.Code != http.StatusBadRequest || response.Error.Message != gate.t(tt.messageKey, nil) {
						t.Fatalf("错误分类不正确：status=%d body=%s", result.Code, result.Body.String())
					}
					if strings.Contains(result.Body.String(), input) || strings.Contains(result.Body.String(), hash) {
						t.Fatal("错误响应泄露了凭据")
					}
					select {
					case <-gate.Done():
						t.Fatal("恢复失败却结束了门禁")
					default:
					}
					if gate.complete || gate.Success() {
						t.Fatal("恢复失败却标记为成功")
					}
					if _, err := store.GetConfig(); !errors.Is(err, ErrConfigCorrupt) {
						t.Fatalf("失败后未保持关闭状态：%v", err)
					}
					var primaryAfter string
					if err := store.db.QueryRow(`SELECT CAST(value AS VARCHAR) FROM settings WHERE key = 'config'`).Scan(&primaryAfter); err != nil || primaryAfter != "null" {
						t.Fatal("失败后主配置被改写")
					}
					if tt.backup != "missing" {
						var backupAfter string
						if err := store.db.QueryRow(`SELECT CAST(value AS VARCHAR) FROM settings WHERE key = 'config.last_good'`).Scan(&backupAfter); err != nil || backupAfter != backupBefore {
							t.Fatal("失败后备用配置被改写")
						}
					}
				})
			}
		})
	}
}
