package exporter

import (
	"bufio"
	"encoding/base64"
	"net"
	"net/smtp"
	"strings"
	"testing"
)

func TestSMTPHelpersNormalization(t *testing.T) {
	host, port := normalizeSMTPTarget(" smtp.gmail.com:465 ", 587)
	if host != "smtp.gmail.com" || port != 465 {
		t.Fatalf("unexpected target normalization: %q:%d", host, port)
	}
	host2, port2 := normalizeSMTPTarget("smtp.office365.com", 0)
	if host2 != "smtp.office365.com" || port2 != 587 {
		t.Fatalf("expected default port 587, got %q:%d", host2, port2)
	}

	if got := normalizeSMTPPassword("smtp.gmail.com", "abcd efgh ijkl mnop"); got != "abcdefghijklmnop" {
		t.Fatalf("expected Gmail app password spaces stripped, got %q", got)
	}
	if got := normalizeSMTPPassword("smtp.office365.com", "abcd efgh ijkl mnop"); got != "abcd efgh ijkl mnop" {
		t.Fatalf("did not expect non-gmail password modified, got %q", got)
	}

	bare, err := extractBareEmail(`"PlayArena Desk" <desk@playarena.in>`)
	if err != nil || bare != "desk@playarena.in" {
		t.Fatalf("expected desk@playarena.in, got %q err=%v", bare, err)
	}
	if _, err := extractBareEmail("not-an-email"); err == nil {
		t.Fatalf("expected invalid email error")
	}

	// Verify LOGIN auth rejects remote plain-text connections and handles Username/Password challenges locally.
	la := loginAuth{username: "user@example.com", password: "secret"}
	if _, _, err := la.Start(&smtp.ServerInfo{Name: "smtp.example.com", TLS: false}); err == nil {
		t.Fatalf("expected error on unencrypted non-localhost server")
	}
	mech, _, err := la.Start(&smtp.ServerInfo{Name: "127.0.0.1", TLS: false})
	if err != nil || mech != "LOGIN" {
		t.Fatalf("unexpected LOGIN start: mech=%q err=%v", mech, err)
	}
	uResp, err := la.Next([]byte("Username:"), true)
	if err != nil || string(uResp) != "user@example.com" {
		t.Fatalf("unexpected username response: %q err=%v", string(uResp), err)
	}
	pResp, err := la.Next([]byte("Password:"), true)
	if err != nil || string(pResp) != "secret" {
		t.Fatalf("unexpected password response: %q err=%v", string(pResp), err)
	}
}

func TestSendEmailHTMLOverMockAuthLoginSMTP(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	var mailFrom, rcptTo, authUser, authPass, body string
	done := make(chan struct{})
	go func() {
		defer close(done)
		r := bufio.NewReader(serverConn)
		writeLine := func(s string) {
			_, _ = serverConn.Write([]byte(s + "\r\n"))
		}
		writeLine("220 mock-smtp.local ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			upper := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(upper, "EHLO"):
				writeLine("250-mock-smtp.local")
				writeLine("250 AUTH LOGIN")
			case upper == "AUTH LOGIN":
				writeLine("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
				uB64, _ := r.ReadString('\n')
				uRaw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(uB64))
				authUser = string(uRaw)
				writeLine("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
				pB64, _ := r.ReadString('\n')
				pRaw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(pB64))
				authPass = string(pRaw)
				writeLine("235 Authentication successful")
			case strings.HasPrefix(upper, "MAIL FROM:"):
				mailFrom = line[len("MAIL FROM:"):]
				writeLine("250 OK")
			case strings.HasPrefix(upper, "RCPT TO:"):
				rcptTo = line[len("RCPT TO:"):]
				writeLine("250 OK")
			case upper == "DATA":
				writeLine("354 End data with <CR><LF>.<CR><LF>")
				var sb strings.Builder
				for {
					dl, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if strings.TrimRight(dl, "\r\n") == "." {
						break
					}
					sb.WriteString(dl)
				}
				body = sb.String()
				writeLine("250 Queued")
			case upper == "QUIT":
				writeLine("221 Bye")
				return
			default:
				writeLine("502 Command not implemented")
			}
		}
	}()

	cfg := SMTPConfig{
		Host:     "smtp.gmail.com",
		Port:     587,
		Username: "desk@playarena.in",
		Password: "abcd efgh ijkl mnop",
		From:     `"PlayArena Center" <desk@playarena.in>`,
	}
	toEmail := `"Parent" <parent@example.com>`
	fromHdr, msgBytes, err := buildEmailHTMLPayload(cfg, toEmail, "support@playarena.in", "Test Invoice", "<h1>Hi</h1>", "Hi")
	if err != nil {
		t.Fatalf("buildEmailHTMLPayload failed: %v", err)
	}
	if err := sendSMTPOnConn(clientConn, "127.0.0.1", 587, nil, cfg, fromHdr, toEmail, msgBytes); err != nil {
		t.Fatalf("sendSMTPOnConn failed: %v", err)
	}
	<-done

	if authUser != "desk@playarena.in" || authPass != "abcd efgh ijkl mnop" {
		t.Fatalf("unexpected AUTH LOGIN credentials: user=%q pass=%q", authUser, authPass)
	}
	if mailFrom != "<desk@playarena.in>" || rcptTo != "<parent@example.com>" {
		t.Fatalf("expected bare SMTP envelopes, got from=%q to=%q", mailFrom, rcptTo)
	}
	if !strings.Contains(body, "Date: ") || !strings.Contains(body, "Message-ID: ") || !strings.Contains(body, "Subject: Test Invoice") {
		t.Fatalf("expected RFC Date/Message-ID/Subject headers, got:\n%s", body)
	}
}

func TestGmail535PreservesErrorInsteadOfEOF(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		r := bufio.NewReader(serverConn)
		writeLine := func(s string) {
			_, _ = serverConn.Write([]byte(s + "\r\n"))
		}
		writeLine("220 smtp.gmail.com ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			upper := strings.ToUpper(strings.TrimRight(line, "\r\n"))
			switch {
			case strings.HasPrefix(upper, "EHLO"):
				writeLine("250-smtp.gmail.com")
				writeLine("250 AUTH LOGIN PLAIN")
			case strings.HasPrefix(upper, "AUTH PLAIN"):
				writeLine("535 5.7.8 Username and Password not accepted")
			case upper == "QUIT":
				writeLine("221 Bye")
				return
			default:
				writeLine("502 Unsupported")
			}
		}
	}()

	cfg := SMTPConfig{
		Host:     "smtp.gmail.com",
		Port:     587,
		Username: "playarenaplvd@gmail.com",
		Password: "normal12pass",
		From:     "playarenaplvd@gmail.com",
	}
	err := sendSMTPOnConn(clientConn, "127.0.0.1", 587, nil, cfg, cfg.From, "cust@example.com", []byte("Subject: Hi\r\n\r\nHi"))
	<-done
	if err == nil {
		t.Fatalf("expected error on 535 response")
	}
	if strings.Contains(err.Error(), "EOF") {
		t.Fatalf("did not expect 535 error to be swallowed by EOF: %v", err)
	}
	// Verify formatSMTPAuthError adds Gmail App Password instructions for gmail hosts.
	formatted := formatSMTPAuthError("smtp.gmail.com", err)
	if !strings.Contains(formatted.Error(), "App Password") {
		t.Fatalf("expected App Password guidance on gmail 535 error, got: %v", formatted)
	}
}
