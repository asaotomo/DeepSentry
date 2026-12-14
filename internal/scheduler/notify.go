package scheduler

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"ai-edr/internal/config"
)

func SendDingTalkMarkdown(webhook, secret, title, markdown string) error {
	return sendDingTalkMarkdown(context.Background(), webhook, secret, title, markdown)
}

func sendDingTalkMarkdown(ctx context.Context, webhook, secret, title, markdown string) error {
	webhook = strings.TrimSpace(webhook)
	if webhook == "" {
		return fmt.Errorf("dingtalk_webhook 未配置")
	}
	if title == "" {
		title = "DeepSentry 定时任务通知"
	}
	if len(markdown) > 12000 {
		markdown = safeTextPrefix(markdown, 12000) + "\n\n...(内容过长已截断，请查看本地报告)..."
	}
	target := webhook
	if strings.TrimSpace(secret) != "" {
		signed, err := signDingTalkURL(webhook, secret, time.Now())
		if err != nil {
			return fmt.Errorf("钉钉通知地址无效")
		}
		target = signed
	}
	body := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": title,
			"text":  markdown,
		},
	}
	return postNotification(ctx, "钉钉", target, body, 12*time.Second, nil, "errcode")
}

func SendFeishuMarkdown(webhook, secret, title, markdown string) error {
	return sendFeishuMarkdown(context.Background(), webhook, secret, title, markdown)
}

func sendFeishuMarkdown(ctx context.Context, webhook, secret, title, markdown string) error {
	webhook = strings.TrimSpace(webhook)
	if webhook == "" {
		return fmt.Errorf("feishu_webhook 未配置")
	}
	if title == "" {
		title = "DeepSentry 定时任务通知"
	}
	if len(markdown) > 12000 {
		markdown = safeTextPrefix(markdown, 12000) + "\n\n...(内容过长已截断，请查看本地报告)..."
	}
	text := title + "\n\n" + markdown
	body := map[string]any{
		"msg_type": "text",
		"content":  map[string]string{"text": text},
	}
	if strings.TrimSpace(secret) != "" {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		body["timestamp"] = ts
		body["sign"] = signFeishu(secret, ts)
	}
	return postNotification(ctx, "飞书", webhook, body, 12*time.Second, nil, "code", "StatusCode")
}

func SendEmailGatewayMarkdown(gatewayURL, token, headerName, to, from, subject, markdown string) error {
	return sendEmailGatewayMarkdown(context.Background(), gatewayURL, token, headerName, to, from, subject, markdown)
}

func sendEmailGatewayMarkdown(ctx context.Context, gatewayURL, token, headerName, to, from, subject, markdown string) error {
	gatewayURL = strings.TrimSpace(gatewayURL)
	if gatewayURL == "" {
		return fmt.Errorf("email_gateway_url 未配置")
	}
	to = strings.TrimSpace(to)
	if to == "" {
		return fmt.Errorf("email_to 未配置")
	}
	if subject == "" {
		subject = "DeepSentry 定时任务通知"
	}
	if len(markdown) > 30000 {
		markdown = safeTextPrefix(markdown, 30000) + "\n\n...(内容过长已截断，请查看本地报告)..."
	}
	body := map[string]any{
		"to":       splitRecipients(to),
		"from":     strings.TrimSpace(from),
		"subject":  subject,
		"markdown": markdown,
		"text":     markdownToText(markdown),
		"source":   "DeepSentry",
	}
	return postNotification(ctx, "邮件网关", gatewayURL, body, 15*time.Second, func(req *http.Request) {
		applyGatewayAuth(req, token, headerName)
	})
}

func postNotification(ctx context.Context, label, target string, body map[string]any, timeout time.Duration, prepare func(*http.Request), statusFields ...string) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s通知地址无效", label)
	}
	req.Header.Set("Content-Type", "application/json")
	if prepare != nil {
		prepare(req)
	}
	resp, err := config.HTTPClient(timeout).Do(req)
	if err != nil {
		// Transport errors include the full webhook URL. Do not persist it in LastResult.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if u, ok := err.(*url.Error); ok {
			return u.Err
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s返回 HTTP %d", label, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return err
	}
	if len(statusFields) > 0 && !notificationResponseOK(raw, statusFields) {
		return fmt.Errorf("%s返回业务错误，请检查通知配置", label)
	}
	return nil
}

func signDingTalkURL(webhook, secret string, now time.Time) (string, error) {
	u, err := url.Parse(webhook)
	if err != nil {
		return "", err
	}
	ts := strconv.FormatInt(now.UnixNano()/int64(time.Millisecond), 10)
	message := ts + "\n" + secret
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(message))
	sign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	q := u.Query()
	q.Set("timestamp", ts)
	q.Set("sign", sign)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func signFeishu(secret, timestamp string) string {
	stringToSign := timestamp + "\n" + secret
	mac := hmac.New(sha256.New, []byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func notificationResponseOK(raw []byte, statusFields []string) bool {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return true
	}
	for _, key := range statusFields {
		if v, ok := obj[key]; ok {
			switch x := v.(type) {
			case float64:
				return x == 0
			case string:
				return x == "" || x == "0"
			}
		}
	}
	return true
}

func splitRecipients(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || r == '\n' || r == ' '
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func applyGatewayAuth(req *http.Request, token, headerName string) {
	token = strings.TrimSpace(token)
	if token == "" {
		return
	}
	headerName = strings.TrimSpace(headerName)
	if headerName == "" {
		headerName = "Authorization"
	}
	if strings.Contains(headerName, ":") {
		parts := strings.SplitN(headerName, ":", 2)
		name := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		if name != "" {
			if value == "" {
				value = token
			} else if strings.Contains(value, "{token}") {
				value = strings.ReplaceAll(value, "{token}", token)
			}
			req.Header.Set(name, value)
		}
		return
	}
	if strings.EqualFold(headerName, "Authorization") {
		if strings.HasPrefix(strings.ToLower(token), "bearer ") || strings.HasPrefix(strings.ToLower(token), "basic ") {
			req.Header.Set(headerName, token)
		} else {
			req.Header.Set(headerName, "Bearer "+token)
		}
		return
	}
	req.Header.Set(headerName, token)
}

func markdownToText(markdown string) string {
	replacer := strings.NewReplacer("#", "", "*", "", "`", "", ">", "", "|", " ")
	return strings.TrimSpace(replacer.Replace(markdown))
}
