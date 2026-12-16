package dockerregistry

// SQL and the public Store surface. The service is small enough to keep in one
// file: create/update/delete/list plus the one lookup the BFF needs before a
// pull or push. Encryption is cipher.go; URL grammar is validate.go.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Store is the panel's registry catalogue.
type Store struct {
	db     *sql.DB
	cipher *cipherKey
	now    func() time.Time
}

// New builds the store. It does not read or create the key: a panel that has
// never saved a password must not create a credential file at startup.
func New(db *sql.DB, keyPath string) *Store {
	return &Store{db: db, cipher: newCipherKey(keyPath), now: time.Now}
}

const entryColumns = `id, url, name, username, secret_cipher, is_builtin,
	created_by, created_at, updated_at, last_used_at`

// List returns every registry without any secret. When the key file is missing
// but a row carries a cipher, HasPassword stays false and CredentialError says
// why: the page must not look like "no password" when the password is merely
// unreadable.
func (s *Store) List(ctx context.Context) ([]View, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+entryColumns+` FROM docker_registries ORDER BY is_builtin DESC, url ASC`)
	if err != nil {
		return nil, fmt.Errorf("list docker registries: %w", err)
	}
	defer rows.Close()
	keyOK := s.cipher.exists()
	out := make([]View, 0, 8)
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e.view(keyOK))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate docker registries: %w", err)
	}
	return out, nil
}

// Get returns one registry (still without the secret).
func (s *Store) Get(ctx context.Context, id string) (View, error) {
	e, err := s.get(ctx, id)
	if err != nil {
		return View{}, err
	}
	return e.view(s.cipher.exists()), nil
}

// Put creates one registry or updates an existing one. An empty Password keeps
// the stored cipher; it never clears it (delete the row to forget it).
func (s *Store) Put(ctx context.Context, id string, in Input) (View, error) {
	urlValue, insecure, err := NormalizeURL(in.URL)
	if err != nil {
		return View{}, err
	}
	now := s.now().UTC()
	if id == "" {
		return s.create(ctx, urlValue, insecure, in, now)
	}
	return s.update(ctx, id, urlValue, insecure, in, now)
}

func (s *Store) create(ctx context.Context, urlValue string, insecure bool, in Input,
	now time.Time) (View, error) {
	id, err := newID()
	if err != nil {
		return View{}, err
	}
	sealed := ""
	if in.Password != "" {
		sealed, err = s.cipher.seal(in.Password, id)
		if err != nil {
			return View{}, err
		}
	}
	created := now.Format(time.RFC3339Nano)
	_, err = s.db.ExecContext(ctx, `INSERT INTO docker_registries
		(id, url, name, username, secret_cipher, is_builtin, created_by, created_at, updated_at)
		VALUES (?,?,?,?,?,0,?,?,?)`,
		id, urlValue, in.Name, in.Username, sealed, in.Actor, created, created)
	if err != nil {
		if isUnique(err) {
			return View{}, ErrDuplicate
		}
		return View{}, fmt.Errorf("create docker registry: %w", err)
	}
	return View{ID: id, URL: urlValue, Name: in.Name, Username: in.Username,
		HasPassword: sealed != "", Insecure: insecure,
		CreatedAt: &now, UpdatedAt: &now}, nil
}

func (s *Store) update(ctx context.Context, id, urlValue string, insecure bool, in Input,
	now time.Time) (View, error) {
	existing, err := s.get(ctx, id)
	if err != nil {
		return View{}, err
	}
	urlValue = s.keepURL(existing, urlValue)
	sealed := existing.SecretCipher
	if in.Password != "" {
		sealed, err = s.cipher.seal(in.Password, id)
		if err != nil {
			return View{}, err
		}
	}
	name, username := in.Name, in.Username
	if name == "" {
		name = existing.Name
	}
	if username == "" {
		username = existing.Username
	}
	updated := now.Format(time.RFC3339Nano)
	_, err = s.db.ExecContext(ctx, `UPDATE docker_registries SET
		url = ?, name = ?, username = ?, secret_cipher = ?, updated_at = ? WHERE id = ?`,
		urlValue, name, username, sealed, updated, id)
	if err != nil {
		if isUnique(err) {
			return View{}, ErrDuplicate
		}
		return View{}, fmt.Errorf("update docker registry: %w", err)
	}
	view := existing.View
	view.URL, view.Name, view.Username = urlValue, name, username
	view.HasPassword = sealed != ""
	view.Insecure = insecure || existing.Insecure
	view.UpdatedAt = &now
	return view.withKey(s.cipher.exists()), nil
}

// keepURL enforces the builtin rule: the Docker Hub row keeps its address, but
// its credential may be replaced.
func (s *Store) keepURL(existing Entry, wanted string) string {
	if existing.Builtin {
		return existing.URL
	}
	return wanted
}

// Delete removes one registry. The builtin Docker Hub row is permanent: the page
// uses it to explain the default and to hold optional Hub credentials.
func (s *Store) Delete(ctx context.Context, id string) error {
	existing, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	if existing.Builtin {
		return ErrBuiltin
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM docker_registries WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete docker registry: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete docker registry rows: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Resolve returns the credential for one image host. ok is false when no row
// matches or the matching row has no password: the caller then pulls/pushes
// anonymously, which is the correct behaviour for a public image.
func (s *Store) Resolve(ctx context.Context, imageOrURL string) (Credential, bool, error) {
	host := hostOf(imageOrURL)
	if host == "" {
		return Credential{}, false, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+entryColumns+
		` FROM docker_registries WHERE secret_cipher <> ''`)
	if err != nil {
		return Credential{}, false, fmt.Errorf("resolve docker registry: %w", err)
	}
	var match *Entry
	for rows.Next() {
		e, scanErr := scanEntry(rows)
		if scanErr != nil {
			rows.Close()
			return Credential{}, false, scanErr
		}
		if match == nil && hostOf(e.URL) == host {
			copied := e
			match = &copied
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return Credential{}, false, fmt.Errorf("iterate docker registries: %w", err)
	}
	if match == nil {
		return Credential{}, false, nil
	}
	secret, openErr := s.cipher.open(match.SecretCipher, match.ID)
	if openErr != nil {
		return Credential{}, false, fmt.Errorf("%w：%s", ErrCiphertext, match.URL)
	}
	_ = s.touch(ctx, match.ID)
	return Credential{Username: match.Username, Password: secret, Server: match.URL}, true, nil
}

// Credential decrypts one row by id. It is the push path: the browser names a
// saved registry, the panel resolves the secret and never returns it.
func (s *Store) Credential(ctx context.Context, id string) (Credential, error) {
	e, err := s.get(ctx, id)
	if err != nil {
		return Credential{}, err
	}
	if e.SecretCipher == "" {
		return Credential{}, ErrNotFound
	}
	secret, err := s.cipher.open(e.SecretCipher, e.ID)
	if err != nil {
		return Credential{}, fmt.Errorf("%w：%s", ErrCiphertext, e.URL)
	}
	_ = s.touch(ctx, id)
	return Credential{Username: e.Username, Password: secret, Server: e.URL}, nil
}

func (s *Store) touch(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE docker_registries SET last_used_at = ? WHERE id = ?`,
		s.now().UTC().Format(time.RFC3339Nano), id)
	return err
}

func (s *Store) get(ctx context.Context, id string) (Entry, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+entryColumns+
		` FROM docker_registries WHERE id = ?`, id)
	e, err := scanEntry(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, ErrNotFound
	}
	return e, err
}

func (e Entry) view(keyOK bool) View {
	v := e.View
	v.HasPassword = e.SecretCipher != ""
	return v.withKey(keyOK)
}

// withKey downgrades a stored password the panel cannot open: the page must
// not look like "no password" when the password is merely unreadable.
func (v View) withKey(keyOK bool) View {
	if v.HasPassword && !keyOK {
		v.HasPassword = false
		v.CredentialError = "凭据不可解密：缺少 state/secrets/docker-registry.key"
	}
	return v
}

type rowScanner interface{ Scan(...any) error }

func scanEntry(row rowScanner) (Entry, error) {
	var (
		e                Entry
		builtin          int
		created, updated string
		lastUsed         sql.NullString
	)
	err := row.Scan(&e.ID, &e.URL, &e.Name, &e.Username, &e.SecretCipher, &builtin,
		&e.CreatedBy, &created, &updated, &lastUsed)
	if err != nil {
		return Entry{}, err
	}
	e.Builtin = builtin != 0
	e.Insecure = strings.HasPrefix(strings.ToLower(e.URL), "http://")
	e.CreatedAt = parseTime(created)
	e.UpdatedAt = parseTime(updated)
	if lastUsed.Valid {
		e.LastUsedAt = parseTime(lastUsed.String)
	}
	return e, nil
}

func parseTime(raw string) *time.Time {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}

func newID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate docker registry id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
