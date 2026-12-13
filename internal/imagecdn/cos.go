package imagecdn

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	qcloudcos "github.com/tencentyun/cos-go-sdk-v5"

	"relay/internal/config"
)

const uploadTimeout = 3 * time.Minute

type COSPublisher struct {
	client            *qcloudcos.Client
	publicBaseURL     string
	objectKeyTemplate string
	now               func() time.Time
	random            io.Reader
}

func NewCOSPublisher(cfg config.COSConfig) (*COSPublisher, error) {
	if !cfg.Enabled {
		return nil, errors.New("Tencent Cloud COS is not configured")
	}
	bucketURL, err := url.Parse(fmt.Sprintf("https://%s.cos.%s.myqcloud.com", cfg.Bucket, cfg.Region))
	if err != nil {
		return nil, errors.New("cannot build Tencent Cloud COS bucket URL")
	}
	client := qcloudcos.NewClient(&qcloudcos.BaseURL{BucketURL: bucketURL}, &http.Client{
		Timeout: uploadTimeout,
		Transport: &qcloudcos.AuthorizationTransport{
			SecretID:  cfg.SecretID,
			SecretKey: cfg.SecretKey,
		},
	})
	return &COSPublisher{
		client:            client,
		publicBaseURL:     strings.TrimRight(cfg.PublicBaseURL, "/"),
		objectKeyTemplate: cfg.ObjectKeyTemplate,
		now:               time.Now,
		random:            rand.Reader,
	}, nil
}

func (p *COSPublisher) Publish(ctx context.Context, data []byte, contentType, extension string) (string, error) {
	if p == nil || p.client == nil || len(data) == 0 {
		return "", errors.New("COS image publisher is unavailable")
	}
	extension = normalizeExtension(extension)
	if extension == "" {
		return "", errors.New("unsupported image extension")
	}
	randomBytes := make([]byte, 12)
	if _, err := io.ReadFull(p.random, randomBytes); err != nil {
		return "", errors.New("cannot generate COS object key")
	}
	objectKey := renderObjectKey(p.objectKeyTemplate, p.now(), hex.EncodeToString(randomBytes), extension)
	options := &qcloudcos.ObjectPutOptions{ObjectPutHeaderOptions: &qcloudcos.ObjectPutHeaderOptions{
		CacheControl:       "public, max-age=31536000, immutable",
		ContentDisposition: "inline",
		ContentType:        contentType,
		ContentLength:      int64(len(data)),
	}}
	response, err := p.client.Object.Put(ctx, objectKey, bytes.NewReader(data), options)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		return "", fmt.Errorf("upload image to COS: %w", err)
	}
	return publicObjectURL(p.publicBaseURL, objectKey), nil
}

func renderObjectKey(template string, now time.Time, randomValue, extension string) string {
	replacements := map[string]string{
		"{Y}":    now.Format("2006"),
		"{M}":    now.Format("01"),
		"{D}":    now.Format("02"),
		"{H}":    now.Format("15"),
		"{m}":    now.Format("04"),
		"{s}":    now.Format("05"),
		"{rand}": randomValue,
		"{ext}":  extension,
	}
	key := template
	for token, value := range replacements {
		key = strings.ReplaceAll(key, token, value)
	}
	if !strings.HasSuffix(strings.ToLower(key), "."+extension) {
		key += "." + extension
	}
	return key
}

func publicObjectURL(baseURL, objectKey string) string {
	segments := strings.Split(objectKey, "/")
	for index, segment := range segments {
		segments[index] = url.PathEscape(segment)
	}
	return strings.TrimRight(baseURL, "/") + "/" + strings.Join(segments, "/")
}

func normalizeExtension(value string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(value), ".")) {
	case "png":
		return "png"
	case "jpeg", "jpg":
		return "jpg"
	case "webp":
		return "webp"
	default:
		return ""
	}
}
