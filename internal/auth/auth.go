// Package auth 实现设备认证所需的标识、Token、Nonce 与 HMAC 证明。
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const proofPrefix = "netrelay-auth-v1"

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateDeviceID 生成 30 字符的设备 ID。
func GenerateDeviceID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "dev_" + strings.ToLower(b32.EncodeToString(b)), nil
}

// GenerateToken 生成 43 字符的 base64url Token。
func GenerateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// GenerateNonce 生成 22 字符的一次性 nonce。
func GenerateNonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// GenerateSessionID 生成会话 ID。
func GenerateSessionID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "sess_" + strings.ToLower(b32.EncodeToString(b)), nil
}

// DecodeToken 校验并解码配置中的 Token。
func DecodeToken(token string) ([]byte, error) {
	key, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, fmt.Errorf("auth: token is not base64url: %w", err)
	}
	if len(key) < 16 {
		return nil, errors.New("auth: token must decode to at least 16 bytes")
	}
	return key, nil
}

// Proof 计算 HMAC-SHA256 证明。
func Proof(token, deviceID, nonce string, ts int64) (string, error) {
	key, err := DecodeToken(token)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "%s\n%s\n%s\n%d", proofPrefix, deviceID, nonce, ts)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Verify 以常量时间校验证明。
func Verify(token, deviceID, nonce, proof string, ts int64) bool {
	want, err := Proof(token, deviceID, nonce, ts)
	if err != nil {
		return false
	}
	return hmac.Equal([]byte(want), []byte(proof))
}
