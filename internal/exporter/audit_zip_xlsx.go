package exporter

import (
	"archive/zip"
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"playarena/internal/models"
)

// SMTPConfig holds mail server parameters for periodic audit report emails.
type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
}

// BuildAuditExcelBytes generates a standard OpenXML (.xlsx) workbook in pure Go.
func BuildAuditExcelBytes(logs []models.AuditLog, centerName string) ([]byte, error) {
	if strings.TrimSpace(centerName) == "" {
		centerName = "PlayArena Center"
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	addEntry := func(name, content string) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write([]byte(content))
		return err
	}

	if err := addEntry("[Content_Types].xml", contentTypesXML); err != nil {
		return nil, err
	}
	if err := addEntry("_rels/.rels", rootRelsXML); err != nil {
		return nil, err
	}
	if err := addEntry("xl/workbook.xml", workbookXML); err != nil {
		return nil, err
	}
	if err := addEntry("xl/_rels/workbook.xml.rels", workbookRelsXML); err != nil {
		return nil, err
	}
	if err := addEntry("xl/styles.xml", stylesXML); err != nil {
		return nil, err
	}

	sheetXML := buildWorksheetXML(logs, centerName)
	if err := addEntry("xl/worksheets/sheet1.xml", sheetXML); err != nil {
		return nil, err
	}

	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// BuildZippedAuditExcel builds an Excel (.xlsx) workbook and packages it inside a .zip archive.
func BuildZippedAuditExcel(logs []models.AuditLog, centerName, dateTag string) (zipBytes []byte, zipFilename string, xlsxFilename string, err error) {
	if strings.TrimSpace(dateTag) == "" {
		dateTag = time.Now().Format("20060102_150405")
	}
	xlsxBytes, err := BuildAuditExcelBytes(logs, centerName)
	if err != nil {
		return nil, "", "", err
	}

	xlsxFilename = fmt.Sprintf("playarena_audit_%s.xlsx", dateTag)
	zipFilename = fmt.Sprintf("playarena_audit_%s.zip", dateTag)

	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	hdr := &zip.FileHeader{
		Name:     xlsxFilename,
		Method:   zip.Deflate,
		Modified: time.Now(),
	}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return nil, "", "", err
	}
	if _, err := w.Write(xlsxBytes); err != nil {
		return nil, "", "", err
	}
	if err := zw.Close(); err != nil {
		return nil, "", "", err
	}
	return zbuf.Bytes(), zipFilename, xlsxFilename, nil
}

type loginAuth struct {
	username string
	password string
}

func (a loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS && !isLocalSMTPHost(server.Name) {
		return "", nil, errors.New("unencrypted connection")
	}
	return "LOGIN", nil, nil
}

func (a loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
	if strings.Contains(prompt, "username") || strings.Contains(prompt, "user") {
		return []byte(a.username), nil
	}
	if strings.Contains(prompt, "password") || strings.Contains(prompt, "pass") {
		return []byte(a.password), nil
	}
	return nil, fmt.Errorf("unexpected SMTP LOGIN challenge: %q", string(fromServer))
}

func isLocalSMTPHost(name string) bool {
	return name == "localhost" || name == "127.0.0.1" || name == "::1"
}

func normalizeSMTPTarget(rawHost string, rawPort int) (string, int) {
	host := strings.TrimSpace(rawHost)
	port := rawPort
	if strings.Contains(host, ":") {
		if h, p, err := net.SplitHostPort(host); err == nil {
			host = strings.TrimSpace(h)
			if parsedPort, perr := strconv.Atoi(strings.TrimSpace(p)); perr == nil && parsedPort > 0 {
				port = parsedPort
			}
		}
	}
	if port <= 0 {
		port = 587
	}
	return host, port
}

func normalizeSMTPPassword(host, password string) string {
	// Gmail App Passwords are often copied from Google Account as "xxxx xxxx xxxx xxxx".
	if strings.Contains(strings.ToLower(host), "gmail.") && len(password) == 19 && strings.Count(password, " ") == 3 {
		return strings.ReplaceAll(password, " ", "")
	}
	return password
}

func extractBareEmail(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("empty email address")
	}
	if addr, err := mail.ParseAddress(s); err == nil && strings.TrimSpace(addr.Address) != "" {
		return strings.TrimSpace(addr.Address), nil
	}
	return "", fmt.Errorf("invalid email address %q", raw)
}

func formatMessageID(fromBare string) string {
	domain := "playarena.local"
	if at := strings.LastIndex(fromBare, "@"); at > -1 && at+1 < len(fromBare) {
		domain = strings.TrimSpace(fromBare[at+1:])
	}
	return fmt.Sprintf("<playarena-%d@%s>", time.Now().UnixNano(), domain)
}

func formatSMTPAuthError(host string, err error) error {
	if err == nil {
		return nil
	}
	lowerHost := strings.ToLower(host)
	lowerErr := strings.ToLower(err.Error())
	if (strings.Contains(lowerHost, "gmail.") || strings.Contains(lowerHost, "googlemail.")) &&
		(strings.Contains(err.Error(), "535") || strings.Contains(lowerErr, "username and password not accepted") || strings.Contains(lowerErr, "badcredentials")) {
		return fmt.Errorf("Gmail rejected login (%w) — enable 2-Step Verification and use a 16-character Google App Password instead of your regular Gmail password", err)
	}
	return fmt.Errorf("SMTP auth failed: %w", err)
}

func dialAndSendSMTP(cfg SMTPConfig, headerFrom, rawTo string, msg []byte, forceLogin bool) error {
	host, port := normalizeSMTPTarget(cfg.Host, cfg.Port)
	if host == "" {
		return errors.New("SMTP host is not configured")
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	tlsCfg := &tls.Config{ServerName: host}

	var conn net.Conn
	var err error
	if port == 465 {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connect SMTP %s: %w", addr, err)
	}
	defer conn.Close()

	return sendSMTPOnConn(conn, host, port, tlsCfg, cfg, headerFrom, rawTo, msg, forceLogin)
}

func sendSMTPMessage(cfg SMTPConfig, headerFrom, rawTo string, msg []byte) error {
	err := dialAndSendSMTP(cfg, headerFrom, rawTo, msg, false)
	if err != nil && (strings.Contains(err.Error(), "504") || strings.Contains(strings.ToLower(err.Error()), "unrecognized authentication")) {
		// Retry on a fresh connection using AUTH LOGIN for relays (e.g., M365) that reject PLAIN.
		if retryErr := dialAndSendSMTP(cfg, headerFrom, rawTo, msg, true); retryErr == nil {
			return nil
		} else {
			return retryErr
		}
	}
	return err
}

func sendSMTPOnConn(conn net.Conn, host string, port int, tlsCfg *tls.Config, cfg SMTPConfig, headerFrom, rawTo string, msg []byte, forceLogin ...bool) error {
	fromBare, err := extractBareEmail(headerFrom)
	if err != nil {
		return fmt.Errorf("invalid sender email: %w", err)
	}
	toBare, err := extractBareEmail(rawTo)
	if err != nil {
		return fmt.Errorf("invalid recipient email: %w", err)
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("SMTP handshake failed: %w", err)
	}
	defer client.Close()

	if port != 465 {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsCfg); err != nil {
				return fmt.Errorf("SMTP STARTTLS failed: %w", err)
			}
		}
	}

	user := strings.TrimSpace(cfg.Username)
	pass := normalizeSMTPPassword(host, cfg.Password)
	if user != "" {
		_, mechs := client.Extension("AUTH")
		upperMechs := strings.ToUpper(mechs)
		useLogin := len(forceLogin) > 0 && forceLogin[0]
		if !useLogin && upperMechs != "" && !strings.Contains(upperMechs, "PLAIN") && strings.Contains(upperMechs, "LOGIN") {
			useLogin = true
		}
		var auth smtp.Auth
		if useLogin {
			auth = loginAuth{username: user, password: pass}
		} else {
			auth = smtp.PlainAuth("", user, pass, host)
		}
		// Never call client.Auth twice on one connection; Go's net/smtp closes the connection on failure.
		if err := client.Auth(auth); err != nil {
			return formatSMTPAuthError(host, err)
		}
	}

	if err := client.Mail(fromBare); err != nil {
		return fmt.Errorf("SMTP MAIL FROM %s failed: %w", fromBare, err)
	}
	if err := client.Rcpt(toBare); err != nil {
		return fmt.Errorf("SMTP RCPT TO %s failed: %w", toBare, err)
	}
	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA failed: %w", err)
	}
	if _, err := wc.Write(msg); err != nil {
		_ = wc.Close()
		return err
	}
	if err := wc.Close(); err != nil {
		return err
	}
	return client.Quit()
}

// SendEmailWithZip sends an email with a .zip attachment via SMTP.
func SendEmailWithZip(cfg SMTPConfig, toEmail, subject, bodyText, attachmentName string, zipData []byte) error {
	host, _ := normalizeSMTPTarget(cfg.Host, cfg.Port)
	toEmail = strings.TrimSpace(toEmail)
	if host == "" {
		return errors.New("SMTP host is not configured")
	}
	if toEmail == "" {
		return errors.New("recipient audit email is not configured")
	}
	from := strings.TrimSpace(cfg.From)
	if from == "" {
		from = strings.TrimSpace(cfg.Username)
	}
	if from == "" {
		return errors.New("SMTP sender address (from or username) is required")
	}
	fromBare, err := extractBareEmail(from)
	if err != nil {
		return fmt.Errorf("invalid SMTP sender address: %w", err)
	}
	if attachmentName == "" {
		attachmentName = "playarena_audit.zip"
	}

	boundary := fmt.Sprintf("PlayArenaBoundary-%d", time.Now().UnixNano())
	var msg bytes.Buffer
	msg.WriteString(fmt.Sprintf("Date: %s\r\n", time.Now().Format(time.RFC1123Z)))
	msg.WriteString(fmt.Sprintf("Message-ID: %s\r\n", formatMessageID(fromBare)))
	msg.WriteString(fmt.Sprintf("From: %s\r\n", from))
	msg.WriteString(fmt.Sprintf("To: %s\r\n", toEmail))
	msg.WriteString(fmt.Sprintf("Subject: %s\r\n", subject))
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString(fmt.Sprintf("Content-Type: multipart/mixed; boundary=%q\r\n", boundary))
	msg.WriteString("\r\n")

	// Plain text part
	msg.WriteString(fmt.Sprintf("--%s\r\n", boundary))
	msg.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	msg.WriteString("Content-Transfer-Encoding: 7bit\r\n\r\n")
	msg.WriteString(bodyText)
	msg.WriteString("\r\n\r\n")

	// Zipped Excel attachment part
	msg.WriteString(fmt.Sprintf("--%s\r\n", boundary))
	msg.WriteString(fmt.Sprintf("Content-Type: application/zip; name=%q\r\n", attachmentName))
	msg.WriteString("Content-Transfer-Encoding: base64\r\n")
	msg.WriteString(fmt.Sprintf("Content-Disposition: attachment; filename=%q\r\n\r\n", attachmentName))

	encoded := base64.StdEncoding.EncodeToString(zipData)
	for i := 0; i < len(encoded); i += 76 {
		end := i + 76
		if end > len(encoded) {
			end = len(encoded)
		}
		msg.WriteString(encoded[i:end])
		msg.WriteString("\r\n")
	}
	msg.WriteString(fmt.Sprintf("--%s--\r\n", boundary))

	return sendSMTPMessage(cfg, from, toEmail, msg.Bytes())
}

func buildEmailHTMLPayload(cfg SMTPConfig, toEmail, replyTo, subject, htmlBody, textBody string) (string, []byte, error) {
	host, _ := normalizeSMTPTarget(cfg.Host, cfg.Port)
	toEmail = strings.TrimSpace(toEmail)
	replyTo = strings.TrimSpace(replyTo)
	if host == "" {
		return "", nil, errors.New("SMTP host is not configured")
	}
	if toEmail == "" {
		return "", nil, errors.New("recipient email address is required")
	}
	from := strings.TrimSpace(cfg.From)
	if from == "" {
		from = strings.TrimSpace(cfg.Username)
	}
	if from == "" {
		from = replyTo
	}
	if from == "" {
		return "", nil, errors.New("SMTP sender address (from, username, or center email) is required")
	}
	fromBare, err := extractBareEmail(from)
	if err != nil {
		return "", nil, fmt.Errorf("invalid SMTP sender address: %w", err)
	}

	boundary := fmt.Sprintf("PlayArenaAlt-%d", time.Now().UnixNano())
	var msg bytes.Buffer
	msg.WriteString(fmt.Sprintf("Date: %s\r\n", time.Now().Format(time.RFC1123Z)))
	msg.WriteString(fmt.Sprintf("Message-ID: %s\r\n", formatMessageID(fromBare)))
	msg.WriteString(fmt.Sprintf("From: %s\r\n", from))
	msg.WriteString(fmt.Sprintf("To: %s\r\n", toEmail))
	if replyTo != "" {
		msg.WriteString(fmt.Sprintf("Reply-To: %s\r\n", replyTo))
	}
	msg.WriteString(fmt.Sprintf("Subject: %s\r\n", subject))
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString(fmt.Sprintf("Content-Type: multipart/alternative; boundary=%q\r\n\r\n", boundary))

	msg.WriteString(fmt.Sprintf("--%s\r\n", boundary))
	msg.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	msg.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	msg.WriteString(textBody)
	msg.WriteString("\r\n\r\n")

	msg.WriteString(fmt.Sprintf("--%s\r\n", boundary))
	msg.WriteString("Content-Type: text/html; charset=utf-8\r\n")
	msg.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	msg.WriteString(htmlBody)
	msg.WriteString(fmt.Sprintf("\r\n--%s--\r\n", boundary))

	return from, msg.Bytes(), nil
}

// SendEmailHTML sends an HTML + plain-text email (used for registration confirmations and customer invoices).
func SendEmailHTML(cfg SMTPConfig, toEmail, replyTo, subject, htmlBody, textBody string) error {
	from, payload, err := buildEmailHTMLPayload(cfg, toEmail, replyTo, subject, htmlBody, textBody)
	if err != nil {
		return err
	}
	return sendSMTPMessage(cfg, from, toEmail, payload)
}

func buildWorksheetXML(logs []models.AuditLog, centerName string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	b.WriteString(`<cols>`)
	widths := []int{22, 22, 16, 14, 18, 18, 22, 46, 16, 48}
	for i, w := range widths {
		b.WriteString(fmt.Sprintf(`<col min="%d" max="%d" width="%d" customWidth="1"/>`, i+1, i+1, w))
	}
	b.WriteString(`</cols><sheetData>`)

	// Title row
	b.WriteString(buildRowXML(1, []string{
		centerName + " — Audit History Export",
		"Generated: " + time.Now().Format("2006-01-02 15:04:05"),
		fmt.Sprintf("Records: %d", len(logs)),
	}, 1))

	// Column headers row
	headers := []string{
		"Audit ID", "Timestamp", "Actor", "Role", "Action",
		"Entity Type", "Entity ID", "Summary", "IP Address", "Details JSON",
	}
	b.WriteString(buildRowXML(2, headers, 1))

	for i, l := range logs {
		vals := []string{
			l.ID, l.CreatedAt, l.ActorUsername, l.ActorRole, l.Action,
			l.EntityType, l.EntityID, l.Summary, l.IPAddress, l.DetailsJSON,
		}
		b.WriteString(buildRowXML(i+3, vals, 0))
	}
	b.WriteString(`</sheetData></worksheet>`)
	return b.String()
}

func buildRowXML(rowNum int, cells []string, styleIdx int) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf(`<row r="%d">`, rowNum))
	for colIdx, val := range cells {
		ref := colName(colIdx) + fmt.Sprintf("%d", rowNum)
		cleaned := stripInvalidXMLChars(val)
		var esc bytes.Buffer
		_ = xml.EscapeText(&esc, []byte(cleaned))
		if styleIdx > 0 {
			b.WriteString(fmt.Sprintf(`<c r="%s" s="%d" t="inlineStr"><is><t>%s</t></is></c>`, ref, styleIdx, esc.String()))
		} else {
			b.WriteString(fmt.Sprintf(`<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, ref, esc.String()))
		}
	}
	b.WriteString(`</row>`)
	return b.String()
}

func colName(idx int) string {
	name := ""
	idx++
	for idx > 0 {
		rem := (idx - 1) % 26
		name = string(rune('A'+rem)) + name
		idx = (idx - 1) / 26
	}
	return name
}

func stripInvalidXMLChars(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 0x9 || r == 0xA || r == 0xD || (r >= 0x20 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) {
			return r
		}
		return -1
	}, s)
}

const contentTypesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
  <Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
  <Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>
</Types>`

const rootRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
</Relationships>`

const workbookXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets>
    <sheet name="Audit Logs" sheetId="1" r:id="rId1"/>
  </sheets>
</workbook>`

const workbookRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
  <Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>`

const stylesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <fonts count="2">
    <font><sz val="11"/><name val="Calibri"/></font>
    <font><b/><sz val="11"/><color rgb="FFFFFFFF"/><name val="Calibri"/></font>
  </fonts>
  <fills count="3">
    <fill><patternFill patternType="none"/></fill>
    <fill><patternFill patternType="gray125"/></fill>
    <fill><patternFill patternType="solid"><fgColor rgb="FF1E293B"/></patternFill></fill>
  </fills>
  <borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>
  <cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>
  <cellXfs count="2">
    <xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>
    <xf numFmtId="0" fontId="1" fillId="2" borderId="0" xfId="0" applyFont="1" applyFill="1"/>
  </cellXfs>
</styleSheet>`
