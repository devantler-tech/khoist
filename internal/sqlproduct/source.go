package sqlproduct

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// query reads one row and one character beyond each limit, so validate can detect an oversized result
// without loading it.
const query = `SELECT left(id, 129), left(value, 1025) FROM public.catalog_rows ORDER BY id LIMIT 101`

var (
	hostPattern = regexp.MustCompile(
		`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`,
	)
	databasePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
)

// Source is one fixed database, with credentials that another owner may rotate at any time.
type Source struct {
	host, database, credentials, authority string
}

// NewSource validates the deployment's fixed connection target.
func NewSource(host, database, credentialsDirectory, authorityFile string) (*Source, error) {
	if len(host) > 253 || !hostPattern.MatchString(host) {
		return nil, errors.New("the database host must be a full lowercase DNS name")
	}
	if !databasePattern.MatchString(database) {
		return nil, errors.New("the database name is invalid")
	}
	return &Source{host, database, credentialsDirectory, authorityFile}, nil
}

// Read opens a new verified connection, so the next call after a rotation uses the new password.
func (s *Source) Read(ctx context.Context) ([]Row, error) {
	config, err := s.config()
	if err != nil {
		return nil, err
	}
	connection, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	defer func() {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = connection.Close(closing)
	}()
	result, err := connection.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(result, pgx.RowToStructByPos[Row])
}

// config takes every setting from this deployment and none from the process environment.
func (s *Source) config() (*pgx.ConnConfig, error) {
	user, err := s.credential("username")
	if err != nil {
		return nil, err
	}
	password, err := s.credential("password")
	if err != nil {
		return nil, err
	}
	authority, err := readProjection(s.authority)
	if err != nil {
		return nil, errTrust
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(authority) {
		return nil, errTrust
	}
	if os.Getenv("PGSERVICE") != "" || os.Getenv("PGSERVICEFILE") != "" {
		return nil, errCredentials
	}
	// The parser reads PG* variables and files for anything left unset, so every option it knows is pinned.
	config, err := pgx.ParseConfig(
		"host=localhost port=5432 dbname=unused user=unused password=unused sslmode=disable " +
			"sslrootcert='' sslcert='' sslkey='' sslpassword='' sslsni=1 sslnegotiation=postgres " +
			"connect_timeout=3 target_session_attrs=any min_protocol_version=3.0 " +
			"max_protocol_version=3.0 channel_binding=prefer require_auth=''",
	)
	if err != nil {
		return nil, errCredentials
	}
	config.Host, config.Port, config.Database = s.host, 5432, s.database
	config.User, config.Password = user, password
	config.ConnectTimeout = 3 * time.Second
	config.Fallbacks = nil
	config.RuntimeParams = map[string]string{
		"application_name":              "khoist-sql-product",
		"default_transaction_read_only": "on",
		"statement_timeout":             "4000",
	}
	config.TLSConfig = &tls.Config{
		RootCAs:    roots,
		ServerName: s.host,
		MinVersion: tls.VersionTLS13,
	}
	return config, nil
}

// readProjection follows Secret rotation symlinks. Check the opened file, so
// a broken projection cannot hold a read slot waiting for a pipe writer.
func readProjection(path string) ([]byte, error) {
	// #nosec G304 -- The path is operator-supplied process configuration, never an HTTP input.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	return io.ReadAll(file)
}

// credential reads one projected Secret key.
func (s *Source) credential(key string) (string, error) {
	content, err := readProjection(filepath.Join(s.credentials, key))
	if err != nil || len(content) == 0 || len(content) > 4096 ||
		bytes.IndexByte(content, 0) >= 0 || strings.TrimSpace(string(content)) == "" {
		return "", errCredentials
	}
	return string(content), nil
}
