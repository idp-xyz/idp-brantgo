package file

import (
	"errors"
	"strings"
	"testing"
)

// Context Map R96 (risk "EVD 登记的文件与 FUL 签发的字节不一致"): EVD files a shipment document only when
// FUL's read of it is the document the event announced and its bytes are the ones FUL holds.
func TestVerifyShipmentFilesOnlyTheIssuedBytes(t *testing.T) {
	const content = "COMMERCIAL INVOICE CI-2026-00001\n"
	want := ShipmentKey{SetID: "docs.1", Kind: ShipmentInvoice, Version: 2, Language: "en"}
	issued := Shipment{ShipmentKey: want, ShipmentID: "shp.1", OrderID: "order.1", OrderRevision: 1, Number: "CI-2026-00001", FileName: "CI-2026-00001-v2-en.txt",
		MimeType: "text/plain", SHA256: Hash([]byte(content)), Size: len(content)}
	for name, c := range map[string]struct {
		edit    func(*Shipment)
		content string
		want    string
	}{
		"the issued document": {func(*Shipment) {}, content, ""},
		"another version":     {func(s *Shipment) { s.Version = 1 }, content, "another document"},
		"another language":    {func(s *Shipment) { s.Language = "zh-CN" }, content, "another document"},
		"another number":      {func(s *Shipment) { s.Number = "CI-2026-00009" }, content, "another number"},
		"other bytes":         {func(*Shipment) {}, strings.ToLower(content), "the bytes"},
		"another size":        {func(s *Shipment) { s.Size++ }, content, "the bytes"},
	} {
		read := issued
		c.edit(&read)
		err := VerifyShipment(want, "CI-2026-00001", read, []byte(c.content))
		if (err == nil) != (c.want == "") || err != nil && (!errors.As(err, new(Mismatch)) || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
