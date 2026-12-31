package migrate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	directiveUp            = "up"
	directiveDown          = "down"
	directiveNoTransaction = "notransaction"
	timestampLayout        = "20060102150405"
)

var (
	filenameRegex  = regexp.MustCompile(`^(\d{14})_([a-z0-9][a-z0-9_]*)\.sql$`)
	slugRegex      = regexp.MustCompile(`^[a-z0-9][a-z0-9_]*$`)
	directiveRegex = regexp.MustCompile(`(?i)^--\s*\+velsu\s+(\S+)\s*$`)
)

// ValidateSlug checks that a migration name slug is safe (lowercase letters,
// digits, and underscores only — no slashes, dots, or path traversal).
func ValidateSlug(slug string) error {
	if !slugRegex.MatchString(slug) {
		return fmt.Errorf("migrate: invalid migration name %q (use lowercase letters, digits, and underscores only)", slug)
	}
	return nil
}

// ParseFilename validates a SQL migration filename of the form
// <YYYYMMDDHHMMSS>_<slug>.sql and returns its version and name slug.
func ParseFilename(filename string) (version, name string, err error) {
	base := path.Base(filename)
	m := filenameRegex.FindStringSubmatch(base)
	if m == nil {
		return "", "", fmt.Errorf("migrate: invalid migration filename %q (expected <YYYYMMDDHHMMSS>_<name>.sql)", filename)
	}
	version, name = m[1], m[2]
	if _, err := time.Parse(timestampLayout, version); err != nil {
		return "", "", fmt.Errorf("migrate: invalid UTC timestamp %q in %q: %w", version, filename, err)
	}
	return version, name, nil
}

// ParseSQL parses a Velsu SQL migration file containing `-- +velsu Up`,
// optional `-- +velsu Down`, and optional `-- +velsu NoTransaction` directives.
// Line endings are normalized to LF before computing the SHA-256 checksum so
// Windows CRLF and Linux LF checkouts match identically.
func ParseSQL(filename string, raw []byte) (Migration, error) {
	version, name, err := ParseFilename(filename)
	if err != nil {
		return Migration{}, err
	}

	normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")

	var (
		section       string
		hasUp         bool
		hasDown       bool
		noTransaction bool
		upLines       []string
		downLines     []string
	)

	for _, line := range strings.Split(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		if m := directiveRegex.FindStringSubmatch(trimmed); m != nil {
			dir := strings.ToLower(m[1])
			switch dir {
			case directiveUp:
				if hasUp {
					return Migration{}, fmt.Errorf("migrate: %q contains duplicate '-- +velsu Up' directive", filename)
				}
				hasUp = true
				section = directiveUp
			case directiveDown:
				if hasDown {
					return Migration{}, fmt.Errorf("migrate: %q contains duplicate '-- +velsu Down' directive", filename)
				}
				hasDown = true
				section = directiveDown
			case directiveNoTransaction:
				noTransaction = true
			default:
				return Migration{}, fmt.Errorf("migrate: %q contains unknown directive '-- +velsu %s'", filename, m[1])
			}
			continue
		}

		switch section {
		case directiveUp:
			upLines = append(upLines, line)
		case directiveDown:
			downLines = append(downLines, line)
		}
	}

	if !hasUp {
		return Migration{}, fmt.Errorf("migrate: %q is missing required '-- +velsu Up' directive", filename)
	}

	upSQL := strings.TrimSpace(strings.Join(upLines, "\n"))
	if upSQL == "" {
		return Migration{}, fmt.Errorf("migrate: %q has an empty '-- +velsu Up' section", filename)
	}
	downSQL := strings.TrimSpace(strings.Join(downLines, "\n"))

	return Migration{
		Version:       version,
		Name:          name,
		UpSQL:         upSQL,
		DownSQL:       downSQL,
		HasDown:       hasDown && downSQL != "",
		NoTransaction: noTransaction,
		Checksum:      ChecksumString(upSQL),
	}, nil
}

// ChecksumString computes the SHA-256 hex digest of s with LF-normalized newlines.
func ChecksumString(s string) string {
	norm := strings.ReplaceAll(s, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

// LoadFS reads all *.sql migration files from dir inside fsys, validates names
// and uniqueness, and returns them sorted in ascending version order.
func LoadFS(fsys fs.FS, dir string) ([]Migration, error) {
	if fsys == nil {
		return nil, fmt.Errorf("migrate: nil fs.FS")
	}
	cleanDir := path.Clean(strings.ReplaceAll(dir, "\\", "/"))
	if cleanDir == "" {
		cleanDir = "."
	}

	entries, err := fs.ReadDir(fsys, cleanDir)
	if err != nil {
		return nil, fmt.Errorf("migrate: read directory %q: %w", cleanDir, err)
	}

	migrations := make([]Migration, 0, len(entries))
	seen := make(map[string]string)

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".sql") {
			continue
		}
		fullPath := path.Join(cleanDir, entry.Name())
		if cleanDir == "." {
			fullPath = entry.Name()
		}
		data, err := fs.ReadFile(fsys, fullPath)
		if err != nil {
			return nil, fmt.Errorf("migrate: read %q: %w", fullPath, err)
		}
		mig, err := ParseSQL(entry.Name(), data)
		if err != nil {
			return nil, err
		}
		if prev, exists := seen[mig.Version]; exists {
			return nil, fmt.Errorf("migrate: duplicate migration version %q (%s and %s)", mig.Version, prev, entry.Name())
		}
		seen[mig.Version] = entry.Name()
		migrations = append(migrations, mig)
	}

	sort.Slice(migrations, func(i, j int) bool {
		return migrations[i].Version < migrations[j].Version
	})
	return migrations, nil
}

// SplitStatements splits SQL text into individual statements separated by ';',
// respecting single-quoted strings, double-quoted identifiers, backtick
// identifiers, line comments (--), block comments (/* */), and PostgreSQL
// dollar-quoted blocks ($$...$$ or $tag$...$tag$).
func SplitStatements(sqlText string) []string {
	var (
		stmts []string
		buf   strings.Builder
		n     = len(sqlText)
		i     = 0
	)

	flush := func() {
		s := strings.TrimSpace(buf.String())
		if s != "" {
			stmts = append(stmts, s)
		}
		buf.Reset()
	}

	for i < n {
		c := sqlText[i]

		// Line comment: -- ...\n
		if c == '-' && i+1 < n && sqlText[i+1] == '-' {
			end := strings.IndexByte(sqlText[i:], '\n')
			if end < 0 {
				buf.WriteString(sqlText[i:])
				break
			}
			buf.WriteString(sqlText[i : i+end+1])
			i += end + 1
			continue
		}

		// Block comment: /* ... */
		if c == '/' && i+1 < n && sqlText[i+1] == '*' {
			end := strings.Index(sqlText[i+2:], "*/")
			if end < 0 {
				buf.WriteString(sqlText[i:])
				break
			}
			buf.WriteString(sqlText[i : i+2+end+2])
			i += 2 + end + 2
			continue
		}

		// Single-quoted string literal ('...' with '' escape).
		if c == '\'' {
			buf.WriteByte(c)
			i++
			for i < n {
				buf.WriteByte(sqlText[i])
				if sqlText[i] == '\'' {
					if i+1 < n && sqlText[i+1] == '\'' {
						i++
						buf.WriteByte(sqlText[i])
						i++
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}

		// Double-quoted identifier ("..." with "" escape) or backtick identifier (`...`).
		if c == '"' || c == '`' {
			quote := c
			buf.WriteByte(c)
			i++
			for i < n {
				buf.WriteByte(sqlText[i])
				if sqlText[i] == quote {
					if i+1 < n && sqlText[i+1] == quote {
						i++
						buf.WriteByte(sqlText[i])
						i++
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}

		// PostgreSQL dollar-quoted string ($tag$...$tag$ or $$...$$).
		if c == '$' {
			if tag, ok := matchDollarTag(sqlText[i:]); ok {
				buf.WriteString(tag)
				i += len(tag)
				end := strings.Index(sqlText[i:], tag)
				if end < 0 {
					buf.WriteString(sqlText[i:])
					break
				}
				buf.WriteString(sqlText[i : i+end+len(tag)])
				i += end + len(tag)
				continue
			}
		}

		if c == ';' {
			flush()
			i++
			continue
		}

		buf.WriteByte(c)
		i++
	}
	flush()
	return stmts
}

func matchDollarTag(s string) (string, bool) {
	if len(s) < 2 || s[0] != '$' {
		return "", false
	}
	if s[1] == '$' {
		return "$$", true
	}
	// Tag identifiers start with ASCII letter or underscore.
	first := s[1]
	if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || first == '_') {
		return "", false
	}
	for i := 2; i < len(s); i++ {
		c := s[i]
		if c == '$' {
			return s[:i+1], true
		}
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return "", false
		}
	}
	return "", false
}
