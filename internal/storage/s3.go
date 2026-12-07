package storage

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
)

// S3Store implements ObjectStore for any S3-compatible object service. It works
// unchanged against Cloudflare R2, AWS S3, MinIO, DigitalOcean Spaces, Wasabi and
// similar providers — only the endpoint, region and credentials differ. Large
// objects are streamed with the SDK manager (multipart) so memory stays bounded.
type S3Store struct {
	client     *s3.Client
	uploader   *manager.Uploader
	downloader *manager.Downloader
	bucket     string
	tempDir    string
	logger     *slog.Logger
}

var _ ObjectStore = (*S3Store)(nil)

// NewS3Store builds an S3-compatible store from configuration. The endpoint is
// taken from R2_ENDPOINT, credentials from R2_ACCESS_KEY_ID / R2_SECRET_ACCESS_KEY
// and the region from R2_REGION (default "auto", the value R2 expects).
func NewS3Store(cfg *config.Config, logger *slog.Logger) (*S3Store, error) {
	region := cfg.R2Region
	if region == "" {
		region = "auto"
	}
	endpoint := strings.TrimRight(cfg.R2Endpoint, "/")

	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background(),
		awsconfig.WithRegion(region),
		awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(cfg.R2AccessKeyID, cfg.R2SecretAccessKey, ""),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("load aws config: %w", err)
	}

	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = cfg.R2PathStyle
	})

	return &S3Store{
		client:     client,
		uploader:   manager.NewUploader(client),
		downloader: manager.NewDownloader(client),
		bucket:     cfg.R2Bucket,
		tempDir:    cfg.TempDir,
		logger:     logger,
	}, nil
}

func (s *S3Store) String() string { return "s3" }

// Download streams the object at key into w using the multipart-aware downloader.
// The downloader requires io.WriterAt; when w is not one, the object is spooled
// through a temp file so memory stays bounded and any writer is supported.
func (s *S3Store) Download(ctx context.Context, key string, w io.Writer) (int64, error) {
	in := &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}
	if wa, ok := w.(io.WriterAt); ok {
		n, err := s.downloader.Download(ctx, wa, in)
		if err != nil {
			return n, fmt.Errorf("s3 download %s/%s: %w", s.bucket, key, err)
		}
		return n, nil
	}

	tmp, err := os.CreateTemp(s.tempDir, "s3dl-*")
	if err != nil {
		return 0, fmt.Errorf("s3 download temp: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	n, derr := s.downloader.Download(ctx, tmp, in)
	if derr != nil {
		_ = tmp.Close()
		return n, fmt.Errorf("s3 download %s/%s: %w", s.bucket, key, derr)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		_ = tmp.Close()
		return n, err
	}
	written, cerr := io.Copy(w, tmp)
	_ = tmp.Close()
	if cerr != nil {
		return written, fmt.Errorf("s3 download copy %s/%s: %w", s.bucket, key, cerr)
	}
	return written, nil
}

// Upload writes r to key using the multipart-aware uploader.
func (s *S3Store) Upload(ctx context.Context, key string, r io.Reader, _ int64, contentType string) error {
	in := &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
		Body:   r,
	}
	if contentType != "" {
		in.ContentType = aws.String(contentType)
	}
	if _, err := s.uploader.Upload(ctx, in); err != nil {
		return fmt.Errorf("s3 upload %s/%s: %w", s.bucket, key, err)
	}
	return nil
}

// Delete removes the object at key. A missing object is not treated as an error.
func (s *S3Store) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return fmt.Errorf("s3 delete %s/%s: %w", s.bucket, key, err)
	}
	return nil
}

// Head returns metadata for key without downloading the body.
func (s *S3Store) Head(ctx context.Context, key string) (ObjectMeta, error) {
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return ObjectMeta{}, fmt.Errorf("s3 head %s/%s: %w", s.bucket, key, err)
	}
	meta := ObjectMeta{Key: key}
	if out.ContentLength != nil {
		meta.Size = *out.ContentLength
	}
	if out.ContentType != nil {
		meta.ContentType = *out.ContentType
	}
	if out.ETag != nil {
		meta.ETag = strings.Trim(*out.ETag, `"`)
	}
	return meta, nil
}
