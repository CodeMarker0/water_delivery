package config

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// S3 is opt-in. Credentials are read only for this dedicated product bucket.
type S3 struct {
	Enabled         bool
	Endpoint        string
	Region          string
	Bucket          string
	Prefix          string
	PathStyle       bool
	AccessKeyID     string `json:"-"`
	SecretAccessKey string `json:"-"`
	PublicBaseURL   string
}

func (r *reader) productS3() S3 {
	if !r.boolean("storage.s3.enabled") {
		return S3{}
	}
	r.v.SetDefault("storage.s3.path_style", true)
	return S3{
		Enabled:         true,
		Endpoint:        strings.TrimRight(strings.TrimSpace(r.value("storage.s3.endpoint", "")), "/"),
		Region:          strings.TrimSpace(r.value("storage.s3.region", "auto")),
		Bucket:          strings.TrimSpace(r.value("storage.s3.bucket", "")),
		Prefix:          strings.Trim(r.value("storage.s3.prefix", "products"), "/"),
		PathStyle:       r.boolean("storage.s3.path_style"),
		AccessKeyID:     r.value("storage.s3.access_key_id", ""),
		SecretAccessKey: r.value("storage.s3.secret_access_key", ""),
		PublicBaseURL:   strings.TrimRight(strings.TrimSpace(r.value("storage.s3.public_base_url", "")), "/"),
	}
}

var (
	bucketName = regexp.MustCompile("^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$")
	regionName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9-]{0,62}$")
	folderName = regexp.MustCompile("^[a-zA-Z0-9_~-][a-zA-Z0-9._~-]*$")
	hostName   = regexp.MustCompile("^[a-zA-Z0-9.-]+$")
)

func safeFolder(v string) bool {
	if v == "" {
		return true
	}
	if len(v) > 512 {
		return false
	}
	for _, part := range strings.Split(v, "/") {
		if !folderName.MatchString(part) {
			return false
		}
	}
	return true
}

func imageEndpoint(value string, public bool) bool {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || strings.ContainsAny(value, "?#%") || u.RawPath != "" {
		return false
	}
	if !hostName.MatchString(u.Hostname()) && net.ParseIP(u.Hostname()) == nil {
		return false
	}
	if u.Port() != "" && !validAddress(u.Host, false) {
		return false
	}
	if public {
		return u.Scheme == "https" && safeFolder(strings.TrimPrefix(u.Path, "/"))
	}
	if u.Path != "" && u.Path != "/" {
		return false
	}
	// Loopback HTTP is useful for a local MinIO or S3 emulator.
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	return u.Scheme == "https" || (u.Scheme == "http" && local)
}

func (s S3) Validate() error {
	if !s.Enabled {
		return nil
	}
	if !imageEndpoint(s.Endpoint, false) {
		return errors.New("invalid PRODUCT_S3_ENDPOINT, use an HTTPS origin or loopback HTTP")
	}
	if !bucketName.MatchString(s.Bucket) || strings.Contains(s.Bucket, "..") || net.ParseIP(s.Bucket) != nil {
		return errors.New("invalid PRODUCT_S3_BUCKET")
	}
	if !regionName.MatchString(s.Region) {
		return errors.New("invalid PRODUCT_S3_REGION")
	}
	if !safeFolder(s.Prefix) {
		return errors.New("invalid PRODUCT_S3_PREFIX")
	}
	if strings.TrimSpace(s.AccessKeyID) == "" || strings.TrimSpace(s.SecretAccessKey) == "" || strings.ContainsAny(s.AccessKeyID+s.SecretAccessKey, "\r\n\t ") {
		return errors.New("missing or invalid product S3 credentials")
	}
	if s.PublicBaseURL != "" && !imageEndpoint(s.PublicBaseURL, true) {
		return errors.New("invalid PRODUCT_S3_PUBLIC_BASE_URL, use an HTTPS URL without query or credentials")
	}
	return nil
}
