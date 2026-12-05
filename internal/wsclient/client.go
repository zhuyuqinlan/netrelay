// Package wsclient 负责客户端 WebSocket 拨号与 TLS 配置。
package wsclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/gorilla/websocket"

	"github.com/zhuyuqinlan/netrelay/internal/config"
	"github.com/zhuyuqinlan/netrelay/internal/protocol"
	"github.com/zhuyuqinlan/netrelay/internal/wsconn"
)

// Dial 连接服务端并校验子协议。
func Dial(ctx context.Context, cfg *config.Client) (*wsconn.Conn, error) {
	u, err := url.Parse(cfg.Server.URL)
	if err != nil {
		return nil, fmt.Errorf("wsclient: invalid url: %w", err)
	}
	dialer := websocket.Dialer{
		HandshakeTimeout:  cfg.Server.ConnectTimeout.D(),
		Subprotocols:      []string{protocol.SubProtocol},
		EnableCompression: false,
	}
	if u.Scheme == "wss" {
		tc := &tls.Config{MinVersion: tls.VersionTLS12}
		if cfg.Server.TLS.ServerName != "" {
			tc.ServerName = cfg.Server.TLS.ServerName
		} else {
			tc.ServerName = u.Hostname()
		}
		if cfg.Server.TLS.InsecureSkipVerify {
			tc.InsecureSkipVerify = true
		}
		if cfg.Server.TLS.CAFile != "" {
			pem, err := os.ReadFile(cfg.Server.TLS.CAFile)
			if err != nil {
				return nil, fmt.Errorf("wsclient: read ca_file: %w", err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return nil, fmt.Errorf("wsclient: ca_file contains no certificates")
			}
			tc.RootCAs = pool
		}
		dialer.TLSClientConfig = tc
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return nil, fmt.Errorf("wsclient: unsupported scheme %q", u.Scheme)
	}

	conn, resp, err := dialer.DialContext(ctx, cfg.Server.URL, nil)
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("wsclient: dial: %w (status %s)", err, resp.Status)
		}
		return nil, fmt.Errorf("wsclient: dial: %w", err)
	}
	if conn.Subprotocol() != protocol.SubProtocol {
		conn.Close()
		return nil, fmt.Errorf("wsclient: server did not negotiate %s", protocol.SubProtocol)
	}
	wc := wsconn.Wrap(conn)
	wc.SetReadLimit(protocol.MaxMessageSize)
	_ = conn.SetReadDeadline(time.Time{})
	return wc, nil
}
