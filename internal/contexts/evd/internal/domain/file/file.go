// Package file is the BusinessFile aggregate: immutable bytes of a declared type. A new version
// names the file it supersedes and a file has at most one successor, so versions form a chain,
// never a tree (EVD-INV-001; Python foundation.file_register).
package file

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strings"
	"unicode/utf8"
)

// Types a business file may declare, with the extensions its name may end in. A bank's text statement (MT940) is
// text/plain; a table a bank exports is text/csv, whose encoding EVD does not check: Chinese banks write GB18030, and who
// reads the table states it.
var extensions = map[string][]string{
	"text/plain":      {".txt", ".sta", ".940", ".mt940"},
	"text/csv":        {".csv", ".tsv", ".txt"},
	"application/xml": {".xml"},
	"application/pdf": {".pdf"},
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": {".xlsx"},
}

// Invalid is returned for bytes that are not valid Base64, empty, too large or not of the declared
// type, and for a file name the type does not allow. Member is the member of the command that is wrong.
type Invalid struct{ Member, Reason string }

const (
	inContent = "content_base64"
	inName    = "file_name"
	inType    = "mime_type"
)

func (e Invalid) Error() string { return "file: " + e.Reason }

// Decode checks name, type and content and returns the bytes and their SHA-256. maxBytes bounds
// the decoded size.
func Decode(name, mimeType, contentBase64 string, maxBytes int) ([]byte, string, error) {
	if err := checkName(name, mimeType); err != nil {
		return nil, "", err
	}
	if base64.StdEncoding.DecodedLen(len(contentBase64)) > maxBytes+2 {
		return nil, "", Invalid{Member: inContent, Reason: "the file is too large"}
	}
	content, err := base64.StdEncoding.Strict().DecodeString(contentBase64)
	if err != nil {
		return nil, "", Invalid{Member: inContent, Reason: "the content is not Base64"}
	}
	return Check(name, mimeType, content, maxBytes)
}

// Check checks name, type and the bytes of a file that arrives as bytes (a formal document TRD
// sealed, formal.go) as Decode checks an upload, and returns the bytes and their SHA-256.
func Check(name, mimeType string, content []byte, maxBytes int) ([]byte, string, error) {
	if err := checkName(name, mimeType); err != nil {
		return nil, "", err
	}
	switch {
	case len(content) == 0:
		return nil, "", Invalid{Member: inContent, Reason: "the file is empty"}
	case len(content) > maxBytes:
		return nil, "", Invalid{Member: inContent, Reason: "the file is too large"}
	case mimeType == "text/plain" && !utf8.Valid(content):
		return nil, "", Invalid{Member: inContent, Reason: "the text is not UTF-8"}
	case mimeType == "text/csv" && bytes.IndexByte(content, 0) >= 0:
		return nil, "", Invalid{Member: inContent, Reason: "the file is not a text: it holds a zero byte"}
	case mimeType == "application/xml" && !bytes.HasPrefix(bytes.TrimLeft(bytes.TrimPrefix(content, []byte("\ufeff")), " \t\r\n"), []byte("<")):
		return nil, "", Invalid{Member: inContent, Reason: "the file is not an XML document"}
	case mimeType == "application/pdf" && !bytes.HasPrefix(content, []byte("%PDF-")):
		return nil, "", Invalid{Member: inContent, Reason: "the file is not a PDF"}
	case strings.HasSuffix(mimeType, "sheet") && !bytes.HasPrefix(content, []byte("PK\x03\x04")):
		return nil, "", Invalid{Member: inContent, Reason: "the file is not an .xlsx workbook"}
	}
	return content, Hash(content), nil
}

// checkName checks the declared type and that the name fits it (the database refuses names of
// more than 255 characters).
func checkName(name, mimeType string) error {
	ends, ok := extensions[mimeType]
	switch {
	case !ok:
		return Invalid{Member: inType, Reason: "a file of this type is not kept"}
	case strings.ContainsAny(name, "/\\\x00"):
		return Invalid{Member: inName, Reason: "the name holds a path separator"}
	case !slices.ContainsFunc(ends, func(ext string) bool { return strings.HasSuffix(strings.ToLower(name), ext) }):
		return Invalid{Member: inName, Reason: "the name of a file of this type ends in " + strings.Join(ends, ", ")}
	case utf8.RuneCountInString(name) > 255 || !utf8.ValidString(name):
		return Invalid{Member: inName, Reason: "the name is longer than 255 characters"}
	}
	return nil
}

// Hash is the SHA-256 of content in lower-case hexadecimal.
func Hash(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}
