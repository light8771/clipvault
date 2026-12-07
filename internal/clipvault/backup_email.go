package clipvault

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

func (bs *BackupService) doEmailBackup(cfg Config, trigger string, forceFull bool) error {
	if bs.isStopped() {
		return errBackupStopped
	}

	if bs.license != nil && !bs.license.CanUsePaidFeatures() {
		return errBackupLicenseRequired
	}
	eb := cfg.Backup.EmailBackup
	if msg := validateEmailBackupEnabled(eb); msg != "" {
		return fmt.Errorf("%s: %s", templateT("backup.incomplete_email_prefix", nil), msg)
	}
	bs.markEmailRunning(trigger)
	fail := func(now time.Time, scope ExportScope, autoFallback bool, partsSent, totalParts, items int, runErr error) error {
		wm, _ := bs.store.GetBackupWatermark(context.Background(), "email")
		bs.setEmailStatus(makeBackupStatus(now, false, scope, autoFallback, wm, runErr.Error(), "", trigger))
		bs.recordBackupHistory("email", trigger, scope.Mode, false, runErr, eb.To, "cvexport", partsSent, items)
		return runErr
	}
	normalizedScope, err := normalizeExportRange(eb.Scope, cfg.Search.TimeZone)
	if err != nil {
		return fail(time.Now(), eb.Scope, false, 0, 0, 0, err)
	}
	eb.Scope = normalizedScope
	scope, autoFallback, err := resolveBackupScope(bs.store, "email", eb.Scope, eb.FullFallbackDays, forceFull)
	if err != nil {
		return fail(time.Now(), eb.Scope, false, 0, 0, 0, err)
	}
	now := time.Now()
	// 无数据可备份时跳过：增量没有新记录、或全量时库为空，
	// 不发送空备份邮件，水位线保持不动。
	var parts []emailBackupPartFile
	var ext string
	var exportedMaxID int64
	total, err := bs.withBackupRows(scope, func(snapshot *exportSnapshot, count int) error {
		var err error
		parts, ext, exportedMaxID, err = snapshot.exportEmailPartFilesSized(eb, scope, count)
		return err
	})
	defer cleanupEmailPartFiles(parts)
	if err != nil {
		return fail(now, scope, autoFallback, 0, 0, total, err)
	}
	if total == 0 {
		wm, _ := bs.store.GetBackupWatermark(context.Background(), "email")
		status := makeBackupStatus(now, true, scope, autoFallback, wm, "", "", trigger)
		status.Skipped = true
		bs.setEmailStatus(status)
		bs.recordBackupHistory("email", trigger, "skipped", true, nil, eb.To, "cvexport", 0, 0)
		bs.logger.Info("email_backup_skipped_empty", map[string]any{"mode": scope.Mode, "trigger": trigger})
		return nil
	}
	totalParts := len(parts)

	for i, part := range parts {
		size, err := emailBackupFileMessageSize(eb, ext, now, i, totalParts, part.path)
		if err != nil {
			return fail(now, scope, autoFallback, 0, totalParts, total, err)
		}
		if size > int64(eb.MaxPartSize) {
			return fail(now, scope, autoFallback, 0, totalParts, total,
				fmt.Errorf("%s", templateT("backup.err_part_too_large", map[string]any{"i": i + 1, "total": totalParts, "size": size, "limit": eb.MaxPartSize})))
		}
	}

	// 只有跟踪水位线的范围模式才逐片推进；range 是一次性导出，不动水位线。
	advancePerPart := scope.Mode == "incremental" || scope.Mode == "full"
	partScope := scope
	partScope.Mode = "incremental"
	if scope.Mode == "full" {
		previous, wmErr := bs.store.GetBackupWatermark(context.Background(), "email")
		if wmErr != nil {
			return fail(now, scope, autoFallback, 0, totalParts, total, wmErr)
		}
		// 全量快照的修订号要在最后一片成功后才确认。
		partScope.OCRRevision = previous.OCRRevision
		partScope.TagRevision = previous.TagRevision
	}
	lastFilename := ""
	for i, part := range parts {
		filename := emailBackupFilename(ext, now, i, totalParts)
		if err := sendSMTPMessageStream(eb, func(w io.Writer) error {
			return writeEmailBackupMessage(w, eb, ext, now, i, totalParts, part.path)
		}); err != nil {
			bs.sendBackupFailureNotice(eb, now, i, totalParts, ext, err)
			return fail(now, scope, autoFallback, i, totalParts, total,
				fmt.Errorf("%s: %w", templateT("backup.err_send_failed", map[string]any{"i": i + 1, "total": totalParts}), err))
		}
		lastFilename = filename
		if advancePerPart && part.endID > 0 {
			if _, wmErr := updateBackupWatermark(bs.store, "email", partScope, part.endID); wmErr != nil {
				return fail(now, scope, autoFallback, i+1, totalParts, total,
					fmt.Errorf("%s: %w", templateT("backup.err_progress_after_part", map[string]any{"i": i + 1}), wmErr))
			}
		}
	}

	// 全量备份：所有片段发送完成，刷新全量时间（增量备份的 LastFullAt
	// 由逐片推进保留不变）。
	wm, _ := bs.store.GetBackupWatermark(context.Background(), "email")
	if scope.Mode == "full" {
		var wmErr error
		wm, wmErr = updateBackupWatermark(bs.store, "email", scope, exportedMaxID)
		if wmErr != nil {
			bs.logger.Error("email_backup_watermark_failed", wmErr, map[string]any{"mode": scope.Mode})
			return fail(now, scope, autoFallback, totalParts, totalParts, total,
				fmt.Errorf("%s: %w", templateT("backup.err_progress_final", nil), wmErr))
		}
	}
	statusFile := lastFilename
	if totalParts > 1 {
		statusFile = fmt.Sprintf("%d part(s)", totalParts)
	}
	bs.setEmailStatus(makeBackupStatus(now, true, scope, autoFallback, wm, "", statusFile, trigger))
	bs.recordBackupHistory("email", trigger, scope.Mode, true, nil, eb.To, ext, totalParts, total)
	bs.logger.Info("email_backup_ok", map[string]any{"to": eb.To, "parts": totalParts, "mode": scope.Mode, "autoFallback": autoFallback, "trigger": trigger})
	return nil
}

func (bs *BackupService) isStopped() bool {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	return bs.stopped
}

func sendSMTPMessage(cfg EmailBackupConfig, msg []byte) error {
	return sendSMTPMessageStream(cfg, func(w io.Writer) error {
		_, err := w.Write(msg)
		return err
	})
}

func sendSMTPMessageStream(cfg EmailBackupConfig, writeMessage func(io.Writer) error) error {
	if problems := smtpDeliveryErrors(cfg); len(problems) > 0 {
		return fmt.Errorf("%s: %s", templateT("backup.smtp_incomplete", nil), translateBackupMissingList(problems))
	}
	host := strings.TrimSpace(cfg.SMTPHost)
	from, _ := mail.ParseAddress(strings.TrimSpace(cfg.From))
	to, _ := mail.ParseAddress(strings.TrimSpace(cfg.To))
	smtpUser := strings.TrimSpace(cfg.SMTPUser)

	addr := net.JoinHostPort(host, strconv.Itoa(cfg.SMTPPort))
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}

	var client *smtp.Client
	if cfg.SMTPPort == 465 {
		conn, err := tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
		if err != nil {
			return fmt.Errorf("%s: %w", templateT("backup.err_smtp_tls", nil), err)
		}
		if err := conn.SetDeadline(time.Now().Add(smtpOperationTimeout)); err != nil {
			conn.Close()
			return fmt.Errorf("%s: %w", templateT("backup.err_smtp_timeout", nil), err)
		}
		client, err = smtp.NewClient(conn, host)
		if err != nil {
			conn.Close()
			return fmt.Errorf("%s: %w", templateT("backup.err_smtp_handshake", nil), err)
		}
	} else {
		conn, err := dialer.Dial("tcp", addr)
		if err != nil {
			return fmt.Errorf("%s: %w", templateT("backup.err_smtp_connect", nil), err)
		}
		if err := conn.SetDeadline(time.Now().Add(smtpOperationTimeout)); err != nil {
			conn.Close()
			return fmt.Errorf("%s: %w", templateT("backup.err_smtp_timeout", nil), err)
		}
		client, err = smtp.NewClient(conn, host)
		if err != nil {
			conn.Close()
			return fmt.Errorf("%s: %w", templateT("backup.err_smtp_handshake", nil), err)
		}
		if ok, _ := client.Extension("STARTTLS"); !ok {
			client.Close()
			return fmt.Errorf("%s", templateT("backup.err_smtp_starttls_unsupported", nil))
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			client.Close()
			return fmt.Errorf("%s: %w", templateT("backup.err_smtp_starttls", nil), err)
		}
	}
	defer client.Close()

	if smtpUser != "" {
		if ok, _ := client.Extension("AUTH"); !ok {
			return fmt.Errorf("%s", templateT("backup.err_smtp_noauth", nil))
		}
		if err := client.Auth(smtp.PlainAuth("", smtpUser, cfg.SMTPPass, host)); err != nil {
			return fmt.Errorf("%s: %w", templateT("backup.err_smtp_auth", nil), err)
		}
	}
	if err := client.Mail(from.Address); err != nil {
		return fmt.Errorf("%s: %w", templateT("backup.err_smtp_from_rejected", nil), err)
	}
	if err := client.Rcpt(to.Address); err != nil {
		return fmt.Errorf("%s: %w", templateT("backup.err_smtp_to_rejected", nil), err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("%s: %w", templateT("backup.err_smtp_data", nil), err)
	}
	if err := writeMessage(w); err != nil {
		w.Close()
		return fmt.Errorf("%s: %w", templateT("backup.err_smtp_write", nil), err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("%s: %w", templateT("backup.err_smtp_submit", nil), err)
	}
	_ = client.Quit()
	return nil
}
