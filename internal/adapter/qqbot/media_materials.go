package qqbot

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
)

const maxMarkdownImageBytes = 10 << 20

var markdownImageTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
}

func validateMarkdownImage(fileName string, data []byte) (string, error) {
	name := strings.TrimSpace(fileName)
	if name == "" || name == "." || name == ".." || len(name) > 200 || filepath.Base(name) != name || strings.ContainsAny(name, `/\:`) || strings.ContainsRune(name, 0) {
		return "", &APIError{Code: "adapter_invalid_target", Message: "图片文件名无效（仅支持单个文件名，最长 200 字节）"}
	}
	contentType, ok := markdownImageTypes[strings.ToLower(filepath.Ext(name))]
	if !ok {
		return "", &APIError{Code: "adapter_invalid_target", Message: "Markdown 素材仅支持 png、jpeg、gif 或 webp 图片"}
	}
	if len(data) == 0 || len(data) > maxMarkdownImageBytes {
		return "", &APIError{Code: "adapter_invalid_target", Message: "Markdown 素材图片必须为 1 字节至 10 MiB"}
	}
	return contentType, nil
}

// UploadMarkdownImage 按官方素材管理流程上传图片：media-images/prepare 申领
// 预签名地址，PUT 直传图片二进制，media-images/complete 完成上传并返回
// qqbot-media://image/v1/<token> 引用。该引用可直接写入 Markdown 消息内容。
func (r *QQRuntime) UploadMarkdownImage(ctx context.Context, fileName string, data []byte) (map[string]any, error) {
	contentType, err := validateMarkdownImage(fileName, data)
	if err != nil {
		return nil, err
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	fileName = strings.TrimSpace(fileName)
	md5Sum := md5.Sum(data)
	sha1Sum := sha1.Sum(data)
	md5Hex := hex.EncodeToString(md5Sum[:])
	sha1Hex := hex.EncodeToString(sha1Sum[:])
	var prepared struct {
		UploadID     string `json:"upload_id"`
		PresignedURL string `json:"presigned_url"`
		ExpiresIn    int    `json:"expires_in"`
	}
	prepareBody := map[string]any{
		"file_name":    fileName,
		"file_size":    len(data),
		"content_type": contentType,
		"md5":          md5Hex,
		"sha1":         sha1Hex,
	}
	if err := r.request(ctx, http.MethodPost, r.config.APIBase+"/v2/media-images/prepare", prepareBody, &prepared, ""); err != nil {
		return nil, err
	}
	if prepared.UploadID == "" || prepared.PresignedURL == "" {
		return nil, &APIError{Code: "adapter_protocol_error", Message: "QQ 素材预上传未返回 upload_id 或预签名地址"}
	}
	putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, prepared.PresignedURL, bytes.NewReader(data))
	if err != nil {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "素材预签名上传地址无效"}
	}
	// 预签名 PUT 不携带平台 Authorization，仅携带与 prepare 完全一致的 Content-Type。
	putReq.Header.Set("Content-Type", contentType)
	putReq.ContentLength = int64(len(data))
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		return nil, &APIError{Code: "adapter_network_error", Message: "QQ 素材图片上传 HTTP PUT 失败", Retryable: true}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(putResp.Body, 1<<20))
	putResp.Body.Close()
	if putResp.StatusCode < 200 || putResp.StatusCode >= 300 {
		return nil, &APIError{Code: "adapter_api_failed", Message: "QQ 素材图片上传返回 HTTP " + http.StatusText(putResp.StatusCode), Retryable: putResp.StatusCode >= 500}
	}
	uploadMD5 := md5Hex
	if etag := strings.ToLower(strings.Trim(strings.TrimSpace(putResp.Header.Get("ETag")), `"`)); etag != "" {
		uploadMD5 = etag
	}
	var out struct {
		ImageID    string `json:"image_id"`
		URL        string `json:"url"`
		TTL        int    `json:"ttl"`
		PreviewURL string `json:"preview_url"`
	}
	completeBody := map[string]any{"upload_id": prepared.UploadID, "md5": uploadMD5}
	if err := r.request(ctx, http.MethodPost, r.config.APIBase+"/v2/media-images/complete", completeBody, &out, ""); err != nil {
		return nil, err
	}
	if strings.TrimSpace(out.URL) == "" {
		return nil, &APIError{Code: "adapter_protocol_error", Message: "QQ 素材上传完成未返回 Markdown 引用"}
	}
	return map[string]any{"imageId": out.ImageID, "url": out.URL, "ttl": out.TTL, "previewUrl": out.PreviewURL}, nil
}

// MarkdownImages 查询当前机器人有效的 Markdown 素材图片，按上传时间倒序。
func (r *QQRuntime) MarkdownImages(ctx context.Context, cursor string) (map[string]any, error) {
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	endpoint := r.config.APIBase + "/v2/media-images"
	if value := strings.TrimSpace(cursor); value != "" {
		endpoint += "?cursor=" + url.QueryEscape(value)
	}
	out := map[string]any{}
	if err := r.request(ctx, http.MethodGet, endpoint, nil, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteMarkdownImage 删除指定素材图片并释放数量配额；已发送消息不受影响。
func (r *QQRuntime) DeleteMarkdownImage(ctx context.Context, imageID string) error {
	imageID = strings.TrimSpace(imageID)
	if imageID == "" || imageID == "." || imageID == ".." || strings.ContainsAny(imageID, `/\`) {
		return &APIError{Code: "adapter_invalid_target", Message: "imageId 无效"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return err
	}
	return r.request(ctx, http.MethodDelete, r.config.APIBase+"/v2/media-images/"+url.PathEscape(imageID)+"/delete", nil, nil, "")
}
