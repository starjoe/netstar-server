package localusers

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"time"
)

type mailSettings struct {
	endpoint string
	host     string
	username string
	password string
	from     string
}

func validMailbox(value string) bool {
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value && len(value) <= 254 && !strings.ContainsAny(value, " \t\r\n<>")
}

func recoveryMailSettings() (mailSettings, error) {
	settings := mailSettings{
		endpoint: os.Getenv("NB_SELFHOST_SMTP_ADDR"),
		username: os.Getenv("NB_SELFHOST_SMTP_USERNAME"),
		password: os.Getenv("NB_SELFHOST_SMTP_PASSWORD"),
		from:     os.Getenv("NB_SELFHOST_SMTP_FROM"),
	}
	host, port, err := net.SplitHostPort(settings.endpoint)
	number, parseErr := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || parseErr != nil || number == 0 || settings.username == "" || settings.password == "" || !validMailbox(settings.from) {
		return mailSettings{}, errors.New("email recovery requires a valid SMTP host:port, sender, username and password")
	}
	settings.host = host
	return settings, nil
}

func (settings mailSettings) send(ctx context.Context, to, code string) error {
	if !validMailbox(to) {
		return errInvalid
	}
	dialer := tls.Dialer{Config: &tls.Config{ServerName: settings.host, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", settings.endpoint)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, settings.host)
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.Auth(smtp.PlainAuth("", settings.username, settings.password, settings.host)); err != nil {
		return err
	}
	if err := client.Mail(settings.from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	message, err := client.Data()
	if err != nil {
		return err
	}
	body := fmt.Sprintf("From: %s\r\nTo: %s\r\nDate: %s\r\nSubject: NetStar password recovery\r\n"+
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n"+
		"Your one-time NetStar recovery code is valid for 10 minutes.\r\n"+
		"NetStar 找回密码验证码，10 分钟内有效。\r\n\r\n%s\r\n\r\n"+
		"Enter it only on your NetStar sign-in site. Never share it. Ignore this message if you did not request it.\r\n"+
		"请仅在自己的 NetStar 登录站点使用，切勿转发。如非本人申请，请忽略。\r\n",
		settings.from, to, time.Now().UTC().Format(time.RFC1123Z), code)
	if _, err := io.WriteString(message, body); err != nil {
		return err
	}
	if err := message.Close(); err != nil {
		return err
	}
	_ = client.Quit()
	return nil
}
