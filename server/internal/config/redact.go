package config

import (
	"io"
	"net/url"
	"strings"
)

// secretLength is the shortest part of an address path treated as an access key. RPC
// providers put keys of 32 characters or more there.
const secretLength = 16

// passwordLength is the shortest password hidden outside its address. Anything shorter is a
// placeholder next to a key, and hiding it would garble the log.
const passwordLength = 4

// RedactLogs returns a writer that removes the credentials of the given addresses from
// everything written to w: passwords, and access keys in the user part, paths and queries, but
// not in host names. Client errors repeat the whole address, so hiding it in our own messages
// is not enough.
func RedactLogs(w io.Writer, addresses ...string) io.Writer {
	var pairs []string
	for _, address := range addresses {
		scheme, rest, ok := strings.Cut(address, "://")
		if !ok {
			continue
		}
		authority, path := rest, ""
		if i := strings.IndexAny(rest, "/?"); i >= 0 {
			authority, path = rest[:i], rest[i:]
		}
		host := authority
		var secrets []string
		if i := strings.LastIndex(authority, "@"); i >= 0 {
			host = authority[i+1:]
			user, password, _ := strings.Cut(authority[:i], ":")
			if len(user) >= secretLength {
				secrets = append(secrets, user)
			}
			if len(password) >= passwordLength {
				secrets = append(secrets, password)
				if plain, err := url.PathUnescape(password); err == nil && plain != password {
					secrets = append(secrets, plain)
				}
			}
		}
		for _, part := range strings.FieldsFunc(path, func(r rune) bool { return strings.ContainsRune("/?&=", r) }) {
			if len(part) >= secretLength {
				secrets = append(secrets, part)
			}
		}
		if len(secrets) == 0 && host == authority {
			continue
		}
		pairs = append(pairs, address, scheme+"://"+host)
		for _, s := range secrets {
			pairs = append(pairs, s, "[hidden]")
		}
	}
	if len(pairs) == 0 {
		return w
	}
	return &redactingWriter{w: w, replacer: strings.NewReplacer(pairs...)}
}

type redactingWriter struct {
	w        io.Writer
	replacer *strings.Replacer
}

func (r *redactingWriter) Write(p []byte) (int, error) {
	if _, err := r.replacer.WriteString(r.w, string(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}
