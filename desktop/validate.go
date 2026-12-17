package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/zhuyuqinlan/netrelay/internal/clientcore"
	"github.com/zhuyuqinlan/netrelay/internal/config"
)

// 服务名称规则与服务端 registry 保持一致。
var serviceNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// 参数名 → 面向用户的中文名称，用于把解码/校验错误转成可读文案。
var paramLabels = map[string]string{
	"id":              "映射 ID",
	"mappingid":       "映射 ID",
	"listen":          "监听地址",
	"device":          "目标设备",
	"service":         "目标服务",
	"enabled":         "启用状态",
	"name":            "服务名称",
	"target":          "本地目标地址",
	"description":     "服务描述",
	"level":           "日志级别",
	"limit":           "返回条数",
	"device_name":     "设备名称",
	"devicename":      "设备名称",
	"server_password": "服务端密码",
	"serverpassword":  "服务端密码",
	"server_url":      "服务器地址",
	"serverurl":       "服务器地址",
	"log_level":       "日志级别",
	"loglevel":        "日志级别",
	"log_format":      "日志格式",
	"logformat":       "日志格式",
}

func paramLabel(field string) string {
	key := strings.ToLower(strings.TrimSpace(field))
	if i := strings.LastIndexByte(key, '.'); i >= 0 {
		key = key[i+1:]
	}
	return paramLabels[key]
}

// decodeParams 严格解析参数并返回中文错误，避免把 encoding/json 的英文细节抛给用户。
func decodeParams(params map[string]any, out any) error {
	if params == nil {
		params = map[string]any{}
	}
	b, err := json.Marshal(params)
	if err != nil {
		return errors.New("参数格式不正确")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			if label := paramLabel(typeErr.Field); label != "" {
				return fmt.Errorf("参数「%s」类型不正确，请检查输入格式", label)
			}
			return errors.New("参数类型不正确，请检查输入格式")
		}
		const unknownPrefix = `json: unknown field "`
		if msg := err.Error(); strings.HasPrefix(msg, unknownPrefix) {
			field := strings.TrimSuffix(strings.TrimPrefix(msg, unknownPrefix), `"`)
			if label := paramLabel(field); label != "" {
				return fmt.Errorf("不支持的参数「%s」", label)
			}
			return fmt.Errorf("不支持的参数「%s」", field)
		}
		return errors.New("参数格式不正确")
	}
	return nil
}

// validateHostPort 校验 host:port 形式并给出字段级中文错误。
func validateHostPort(addr, label, example string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return fmt.Errorf("%s不能为空", label)
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil || strings.TrimSpace(host) == "" {
		return fmt.Errorf("%s格式不正确，应为 主机:端口，例如 %s", label, example)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("%s的端口无效，范围为 1-65535", label)
	}
	return nil
}

// validatePublishParams 校验发布服务的参数。
func validatePublishParams(name, target, description string) error {
	if err := validateHostPort(target, "本地目标地址", "127.0.0.1:8080"); err != nil {
		return err
	}
	if len(target) > 255 {
		return errors.New("本地目标地址不能超过 255 个字符")
	}
	if name != "" && !serviceNamePattern.MatchString(name) {
		return errors.New("服务名称不合法：只能包含小写字母、数字、连字符（-）和下划线（_），以字母或数字开头，最长 32 个字符")
	}
	if len(description) > 200 {
		return errors.New("服务描述不能超过 200 个字符")
	}
	return nil
}

// validateMappingParams 校验新增映射的参数。
func validateMappingParams(id, listen, service string) error {
	if err := validateHostPort(listen, "监听地址", "127.0.0.1:18080"); err != nil {
		return err
	}
	if service == "" {
		return errors.New("目标服务不能为空")
	}
	if len(id) > 64 {
		return errors.New("映射 ID 不能超过 64 个字符")
	}
	if strings.ContainsAny(id, " \t\r\n") {
		return errors.New("映射 ID 不能包含空白字符")
	}
	return nil
}

// validateServerURL 校验并归一化服务器地址。
func validateServerURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("服务器地址不能为空")
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return "", errors.New("服务器地址不能包含空白字符")
	}
	lower := strings.ToLower(raw)
	if strings.Contains(raw, "://") &&
		!strings.HasPrefix(lower, "ws://") &&
		!strings.HasPrefix(lower, "wss://") &&
		!strings.HasPrefix(lower, "http://") &&
		!strings.HasPrefix(lower, "https://") {
		return "", errors.New("服务器地址格式不正确，请填写域名、IP 或 wss:// 开头的完整地址")
	}
	normalized := config.NormalizeServerURL(raw)
	u, err := url.Parse(normalized)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("服务器地址格式不正确，请填写域名、IP 或 wss:// 开头的完整地址")
	}
	if p := u.Port(); p != "" {
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return "", errors.New("服务器地址的端口无效，范围为 1-65535")
		}
	}
	return normalized, nil
}

// validateLogOptions 校验日志级别与格式，并返回归一化后的值。
func validateLogOptions(level, format string) (string, string, error) {
	if level != "" {
		lv := strings.ToLower(strings.TrimSpace(level))
		switch lv {
		case "debug", "info", "warn", "error":
			level = lv
		default:
			return "", "", errors.New("日志级别无效，可选值：debug、info、warn、error")
		}
	}
	if format != "" {
		f := strings.ToLower(strings.TrimSpace(format))
		switch f {
		case "text", "json":
			format = f
		default:
			return "", "", errors.New("日志格式无效，可选值：text、json")
		}
	}
	return level, format, nil
}

// validateLogQuery 校验日志查询参数。
func validateLogQuery(level string, limit int) error {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", "debug", "info", "warn", "error":
	default:
		return errors.New("日志级别无效，可选值：debug、info、warn、error")
	}
	if limit < 0 {
		return errors.New("返回条数不能为负数")
	}
	if limit > 2000 {
		return errors.New("返回条数不能超过 2000")
	}
	return nil
}

// translateCoreError 把核心层的通用错误转成中文操作提示。
func translateCoreError(action string, err error) error {
	switch {
	case errors.Is(err, clientcore.ErrOffline):
		return fmt.Errorf("%s：当前离线，请先恢复与服务器的连接", action)
	case errors.Is(err, clientcore.ErrMappingExists):
		return fmt.Errorf("%s：映射 ID 已存在，请更换后重试", action)
	case errors.Is(err, clientcore.ErrMappingNotFound):
		return fmt.Errorf("%s：映射不存在或已被删除", action)
	case errors.Is(err, clientcore.ErrClosedCore):
		return fmt.Errorf("%s：客户端连接已关闭，请重新连接", action)
	}
	return fmt.Errorf("%s：%w", action, err)
}

// formatMappingError 把映射监听失败（端口占用、权限不足等）转成中文说明。
func formatMappingError(action, id string, err error) error {
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "listen" {
		addr := ""
		if opErr.Addr != nil {
			addr = opErr.Addr.String()
		}
		reason := ""
		if opErr.Err != nil {
			reason = strings.ToLower(opErr.Err.Error())
		}
		switch {
		case strings.Contains(reason, "address already in use") || strings.Contains(reason, "only one usage of each socket address"):
			if addr != "" {
				return fmt.Errorf("%s：映射「%s」的监听地址 %s 已被占用，请更换端口", action, id, addr)
			}
			return fmt.Errorf("%s：映射「%s」的监听端口已被占用，请更换端口", action, id)
		case strings.Contains(reason, "permission denied") || strings.Contains(reason, "access is denied"):
			if addr != "" {
				return fmt.Errorf("%s：映射「%s」没有权限监听 %s", action, id, addr)
			}
			return fmt.Errorf("%s：映射「%s」没有权限监听该端口", action, id)
		case strings.Contains(reason, "cannot assign requested address"):
			if addr != "" {
				return fmt.Errorf("%s：映射「%s」无法监听 %s，请检查本机地址是否可用", action, id, addr)
			}
			return fmt.Errorf("%s：映射「%s」无法监听该地址，请检查本机地址是否可用", action, id)
		}
		if addr != "" {
			return fmt.Errorf("%s：映射「%s」无法监听 %s", action, id, addr)
		}
		return fmt.Errorf("%s：映射「%s」无法监听本机端口", action, id)
	}
	return translateCoreError(action, err)
}

// describeConfigSaveError 把配置文件写入/校验错误转成中文提示。
func describeConfigSaveError(err error) error {
	msg := err.Error()
	switch {
	case strings.HasPrefix(msg, "config: create dir"),
		strings.HasPrefix(msg, "config: write"),
		strings.HasPrefix(msg, "config: chmod"),
		strings.HasPrefix(msg, "config: rename"),
		strings.HasPrefix(msg, "config: marshal"):
		return errors.New("保存配置文件失败，请检查目标目录是否可写")
	case strings.HasPrefix(msg, "config: device.name is required"):
		return errors.New("设备名称不能为空")
	case strings.HasPrefix(msg, "config: server.url must be ws:// or wss://"):
		return errors.New("服务器地址格式不正确，请填写域名、IP 或 wss:// 开头的完整地址")
	case strings.HasPrefix(msg, "config: duplicate publish name"):
		return errors.New("发布名称重复，请修改后重试")
	case strings.HasPrefix(msg, "config: duplicate mapping id"):
		return errors.New("映射 ID 重复，请修改后重试")
	case strings.HasPrefix(msg, "config: publish["):
		return errors.New("发布条目缺少服务名称或本地目标地址")
	case strings.HasPrefix(msg, "config: mappings["):
		return errors.New("映射条目缺少 ID、监听地址或目标服务")
	case strings.HasPrefix(msg, "config: nil client config"):
		return errors.New("配置内容为空")
	}
	return fmt.Errorf("保存配置文件失败：%w", err)
}
