package main

import (
	"strings"
	"testing"
)

func TestDecodeParamsFriendlyErrors(t *testing.T) {
	var p struct {
		Name   string `json:"name"`
		Target string `json:"target"`
	}
	if err := decodeParams(map[string]any{"name": "web", "unknown": 1}, &p); err == nil || !strings.Contains(err.Error(), "不支持的参数") {
		t.Fatalf("未知字段应返回中文错误，got %v", err)
	}
	if err := decodeParams(map[string]any{"target": 123}, &p); err == nil || !strings.Contains(err.Error(), "本地目标地址") {
		t.Fatalf("字段类型错误应指明字段，got %v", err)
	}
}

func TestValidatePublishParams(t *testing.T) {
	cases := []struct {
		name, target, desc string
		want               string
	}{
		{"", "", "", "本地目标地址不能为空"},
		{"", "localhost", "", "本地目标地址格式不正确"},
		{"", "127.0.0.1:0", "", "端口无效"},
		{"", "127.0.0.1:8080", strings.Repeat("a", 201), "服务描述不能超过 200"},
		{"Bad Name", "127.0.0.1:8080", "", "服务名称不合法"},
		{"", "127.0.0.1:8080", "", ""},
	}
	for _, tc := range cases {
		err := validatePublishParams(tc.name, tc.target, tc.desc)
		if tc.want == "" {
			if err != nil {
				t.Errorf("期望通过，got %v", err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("want %q, got %v", tc.want, err)
		}
	}
}

func TestValidateMappingParams(t *testing.T) {
	if err := validateMappingParams("", "", "web"); err == nil || !strings.Contains(err.Error(), "监听地址不能为空") {
		t.Fatalf("空监听地址错误不对: %v", err)
	}
	if err := validateMappingParams("", "127.0.0.1:18080", ""); err == nil || !strings.Contains(err.Error(), "目标服务不能为空") {
		t.Fatalf("空服务错误不对: %v", err)
	}
	if err := validateMappingParams("map-1", "127.0.0.1:18080", "web"); err != nil {
		t.Fatalf("应通过: %v", err)
	}
}

func TestValidateServerURL(t *testing.T) {
	for _, raw := range []string{"", "a b", "ftp://example.com", "wss://:443/znet"} {
		if _, err := validateServerURL(raw); err == nil {
			t.Errorf("地址 %q 应报错", raw)
		}
	}
	got, err := validateServerURL("example.com")
	if err != nil || got != "wss://example.com:32920/znet" {
		t.Fatalf("自动补全失败: %q %v", got, err)
	}
	if _, _, err := validateLogOptions("verbose", ""); err == nil || !strings.Contains(err.Error(), "日志级别无效") {
		t.Fatalf("日志级别校验错误不对: %v", err)
	}
	if level, format, err := validateLogOptions("INFO", "JSON"); err != nil || level != "info" || format != "json" {
		t.Fatalf("应归一化为 info/json，got %q %q %v", level, format, err)
	}
	if err := validateLogQuery("info", 100); err != nil {
		t.Fatalf("应通过: %v", err)
	}
	if err := validateLogQuery("bogus", 100); err == nil {
		t.Fatal("非法日志级别应报错")
	}
}
