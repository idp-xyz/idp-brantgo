package pdftext

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/digitorus/pdf"

	"go.idp.xyz/idp-brant/internal/ai/ingest/ingesttest"
)

func deflated(data []byte) []byte {
	var b bytes.Buffer
	w, _ := zlib.NewWriterLevel(&b, zlib.BestCompression)
	_, _ = w.Write(data)
	_ = w.Close()
	return b.Bytes()
}

// rawStream writes a stream object of data as it is, flate one of data deflated.
func rawStream(dict string, data []byte) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
}

func flate(dict, data string) string {
	return rawStream(dict+" /Filter /FlateDecode", deflated([]byte(data)))
}

// revision is what one update of a file says of its objects, by number: "" frees one.
type revision map[int]string

func objects(objs ...string) revision {
	r := revision{}
	for i, o := range objs {
		r[i+1] = o
	}
	return r
}

// revised writes a file revision by revision, each with its own cross-reference section, which names the one before: a
// table with a subsection for each object, or a stream with /Index and the PNG Up predictor.
func revised(stream bool, revs ...revision) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	size, prev := 0, ""
	for _, rev := range revs {
		ids := slices.Sorted(maps.Keys(rev))
		size = max(size, ids[len(ids)-1]+1)
		at := map[int]int{}
		for _, id := range ids {
			if rev[id] != "" {
				at[id] = b.Len()
				fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", id, rev[id])
			}
		}
		start := b.Len()
		if stream {
			at[size] = start
			ids = append(ids, size)
			size++
			var index strings.Builder
			var rows []byte
			last := make([]byte, 7)
			for _, id := range ids {
				row := make([]byte, 7)
				if at[id] > 0 {
					row[0] = 1
					binary.BigEndian.PutUint32(row[1:], uint32(at[id]))
				}
				rows = append(rows, 2)
				for i, c := range row {
					rows = append(rows, c-last[i])
				}
				last = row
				fmt.Fprintf(&index, "%d 1 ", id)
			}
			fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", size-1, flate(fmt.Sprintf("/Type /XRef /Size %d /W [1 4 2] /Index [%s] /Root 1 0 R%s /DecodeParms << /Predictor 12 /Columns 7 >>",
				size, index.String(), prev), string(rows)))
		} else {
			b.WriteString("xref\n")
			for _, id := range ids {
				if at[id] > 0 {
					fmt.Fprintf(&b, "%d 1\n%010d 00000 n \n", id, at[id])
				} else {
					fmt.Fprintf(&b, "%d 1\n0000000000 00001 f \n", id)
				}
			}
			fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R%s >>\n", size, prev)
		}
		fmt.Fprintf(&b, "startxref\n%d\n%%%%EOF\n", start)
		prev = fmt.Sprintf(" /Prev %d", start)
	}
	return b.Bytes()
}

// compact writes objects 1 to len(objs), and one object stream in which the objects numbered ids all begin at the
// start of body.
func compact(ids []int, body string, objs ...string) []byte {
	var b, rows bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	size := max(len(objs), slices.Max(ids)) + 3
	stream, self := size-2, size-1
	row := make([][7]byte, size)
	put := func(id int, body string) {
		row[id][0] = 1
		binary.BigEndian.PutUint32(row[id][1:], uint32(b.Len()))
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", id, body)
	}
	for i, o := range objs {
		put(i+1, o)
	}
	head := ""
	for i, id := range ids {
		head += fmt.Sprintf("%d 0 ", id)
		row[id][0] = 2
		binary.BigEndian.PutUint32(row[id][1:], uint32(stream))
		binary.BigEndian.PutUint16(row[id][5:], uint16(i))
	}
	put(stream, flate(fmt.Sprintf("/Type /ObjStm /N %d /First %d", len(ids), len(head)), head+body))
	at := b.Len()
	for _, r := range row {
		rows.Write(r[:])
	}
	put(self, rawStream(fmt.Sprintf("/Type /XRef /Size %d /W [1 4 2] /Root 1 0 R", size), rows.Bytes()))
	fmt.Fprintf(&b, "startxref\n%d\n%%%%EOF\n", at)
	return b.Bytes()
}

// The parts of a file of one page: object 4 is its font F1, 5 its content; F2 is object 6 and the form X object 7.
const (
	catalog = "<< /Type /Catalog /Pages 2 0 R >>"
	tree    = "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"
	page    = "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 4 0 R /F2 6 0 R %s>> /XObject << /X 7 0 R >> >> /Contents 5 0 R >>"
	simple  = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
	wide    = "<< /Type /Font /Subtype /Type0 /BaseFont /X /Encoding %s /ToUnicode 8 0 R /DescendantFonts [<< /W [%s] >>] >>"
	shown   = "BT /F1 12 Tf 72 700 Td (text) Tj ET "
)

func onePage() string { return fmt.Sprintf(page, "") }

// A small file can ask for as much memory and time as its writer likes, and files come by e-mail. Each of these was read,
// or refused, only after it had filled the memory or taken minutes; what they allocate now is what the bounds allow.
func TestASmallFileCannotAskForMuch(t *testing.T) {
	fonts := func(n int, font string, more ...string) []byte {
		var names, use strings.Builder
		for i := range n {
			fmt.Fprintf(&names, "/G%d 6 0 R ", i)
			fmt.Fprintf(&use, "/G%d 1 Tf ", i)
		}
		return revised(false, objects(append([]string{catalog, tree, fmt.Sprintf(page, names.String()), simple, flate("", use.String()+shown), font, "null"}, more...)...))
	}
	content := func(content string, more ...string) []byte {
		return revised(false, objects(append([]string{catalog, tree, onePage(), simple, content}, more...)...))
	}
	names := "[" + strings.Repeat("/", 4<<20) + "]"
	drawn := flate("", strings.Repeat("/X Do ", 200000)+shown)
	chain := []byte(shown)
	for range 9 {
		chain = deflated(chain)
	}
	far := func(stream bool) []byte {
		return revised(stream, revision{1: catalog, 2: tree, 3: onePage(), 4: simple, 5: flate("", shown), 4000000: "null"})
	}
	text := func(code, first string) []byte { // of 200,000 characters, the last one U+0042 and the code
		return content(flate("", "BT /F2 12 Tf <"+strings.Repeat(code, 5000)+"> Tj ET "+shown), fmt.Sprintf(wide, "/Identity-H", ""), "null",
			flate("", "1 beginbfrange <0000> <FFFF> <"+first+strings.Repeat("0042", 200000)+"> endbfrange"))
	}
	const mib = 1 << 20
	cases := []struct {
		name  string
		data  []byte
		want  Error // but for Actual and AtLeast; no Reason for a file that is read
		alloc uint64
	}{
		// what the library makes a table for
		{"an object number of four million in a table", far(false), Error{Reason: ReasonObjects, Max: 500000}, mib},
		{"an object number of four million in a cross-reference stream", far(true), Error{Reason: ReasonObjects, Max: 500000}, mib},
		// what it holds of the objects it parses
		{"an object stream of four million names", compact([]int{4}, names, catalog, tree, onePage(), "null", flate("", shown)), Error{Reason: ReasonObjects, Max: 500000}, 512 * mib},
		{"one object under four numbers", compact([]int{4, 8, 9, 10}, "["+strings.Repeat("/", 200000)+"]", catalog, tree,
			fmt.Sprintf(page, "/F3 8 0 R /F4 9 0 R /F5 10 0 R "), "null", flate("", "/F3 1 Tf /F4 1 Tf /F5 1 Tf "+shown)), Error{Reason: ReasonObjects, Max: 500000}, 512 * mib},
		{"empty arrays", revised(false, objects(catalog, tree, onePage(), "["+strings.Repeat("[]", 60000)+"]", flate("", shown))), Error{Reason: ReasonObjects, Max: 500000}, 256 * mib},
		{"a string in an object stream", compact([]int{4}, "("+strings.Repeat("a", 32<<20)+")", catalog, tree, onePage(), "null", flate("", shown)),
			Error{Reason: ReasonObjectStreams, Max: 16 << 20}, 128 * mib},
		// what this reader holds
		{"operands of a page", content(flate("", names+shown)), Error{Reason: ReasonObjects, Page: 1, Max: 500000}, 512 * mib},
		{"fonts of a range of widths", fonts(200, fmt.Sprintf(wide, "/Identity-H", "0 65535 500")), Error{Reason: ReasonObjects, Max: 500000}, 128 * mib},
		{"widths over each other", fonts(1, fmt.Sprintf(wide, "/Identity-H", strings.Repeat("0 65534 500 ", 2000))), Error{Reason: ReasonObjects, Max: 500000}, 64 * mib},
		{"fonts of one name of a megabyte", fonts(1, "<< /Type /Font /Subtype /Type1 /BaseFont 9 0 R /Encoding << /Differences [0 "+strings.Repeat("8 0 R ", 200)+"] >> >>",
			"/uni"+strings.Repeat("0041", 1<<18), "/"+strings.Repeat("S", 1<<20)), Error{Reason: ReasonObjects, Max: 500000}, 128 * mib},
		{"code space ranges", content(flate("", "BT /F2 12 Tf <"+strings.Repeat("0001", 20000)+"> Tj ET "+shown), fmt.Sprintf(wide, "8 0 R", ""), "null",
			flate("", "1 begincodespacerange "+strings.Repeat("<FFFFFF> <FFFFFF> ", 20000)+"<0000> <FFFF> endcodespacerange")), Error{Reason: ReasonStructure, Page: 1}, 64 * mib},
		{"a code for a text of 200,000 characters", text("0001", ""), Error{Reason: ReasonCharacters, Page: 1, Max: 210000}, 64 * mib},
		{"a code for a long text that begins with none", text("0001", "0001"), Error{}, 64 * mib},
		{"a code for a long text that ends with none", text("0040", ""), Error{}, 64 * mib},
		// what the filters of a stream make
		{"nine filters", content(rawStream("/Filter ["+strings.Repeat("/FlateDecode ", 9)+"]", chain)), Error{Reason: ReasonStructure, Page: 1}, mib},
		{"rows of 16 MiB of a form drawn again and again", content(drawn, "null", rawStream("/Subtype /Form /Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 16777215 >>", deflated(nil))),
			Error{Reason: ReasonBytes, Max: 128 << 20}, 256 * mib},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.data) > 1200<<10*2 {
				t.Fatalf("a file of %d bytes is not small", len(tc.data))
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			doc, err := Read(tc.data, q01)
			runtime.ReadMemStats(&after)
			if n := after.TotalAlloc - before.TotalAlloc; n > tc.alloc {
				t.Errorf("a file of %d bytes allocated %d MiB", len(tc.data), n>>20)
			}
			refused(t, doc, err, tc.want)
		})
	}
}

// refused checks a refusal but for how much it was, which is more than the most.
func refused(t *testing.T, doc *Document, err error, want Error) {
	t.Helper()
	if want == (Error{}) {
		if doc == nil || err != nil {
			t.Fatalf("not read: %v", err)
		}
		return
	}
	var e *Error
	if doc != nil || !errors.As(err, &e) {
		t.Fatalf("document %v, error %v", doc != nil, err)
	}
	if want.Actual, want.AtLeast = e.Actual, want.Max > 0; *e != want || e.Max > 0 && e.Actual <= e.Max {
		t.Fatalf("refused %+v, want %+v", *e, want)
	}
}

// The time of an extraction is bounded by the bytes gone through, however often the same ones are: a form drawn again
// and again, one content on every page.
func TestTheSumOfAFileIsBounded(t *testing.T) {
	lim := q01
	lim.MaxBytes = 4 << 20
	// deflate blocks without data, which the second filter reads and gives nothing for, and the text
	twice := append([]byte{0x78, 0x9c}, bytes.Repeat([]byte{0, 0, 0, 0xff, 0xff}, 1<<20)...)
	twice = append(twice, deflated([]byte(shown))[2:]...)
	kids := "<< /Type /Pages /Kids [" + strings.Repeat("3 0 R ", 20) + "] /Count 20 >>"
	for name, data := range map[string][]byte{
		"an empty form drawn 5,000 times": revised(false, objects(catalog, tree, onePage(), simple, flate("", shown+strings.Repeat("/X Do ", 5000)), "null", flate("/Subtype /Form", ""))),
		"a page deflated twice":           revised(false, objects(catalog, tree, onePage(), simple, rawStream("/Filter [/FlateDecode /FlateDecode]", deflated(twice)))),
		"one content on 20 pages":         revised(false, objects(catalog, kids, onePage(), simple, flate("", shown+strings.Repeat("n ", 150000)))),
	} {
		doc, err := Read(data, lim)
		refused(t, doc, err, Error{Reason: ReasonBytes, Max: 4 << 20})
		if doc, err = Read(data, q01); err != nil || len(doc.Pages) == 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a /Count that says less than there is
	doc, err := Read(revised(false, objects(catalog, strings.Replace(tree, "3 0 R", strings.Repeat("3 0 R ", 1000), 1), onePage(), simple, flate("", shown))), q01)
	refused(t, doc, err, Error{Reason: ReasonPages, Max: 20})
}

// What the first of two filters makes is not seen: each byte it is given counts for the most it can become, also those
// that are read before the second one begins, and also when an object stream has to be read for the stream's length.
func TestAByteDeflatedTwiceCountsForAllItBecomes(t *testing.T) {
	text := make([]byte, 2000) // which does not deflate well, and so not twice
	for i := range text {
		text[i] = byte(i * i >> 5)
	}
	data := deflated(deflated(text))
	twice := rawStream("/Filter [/FlateDecode /FlateDecode]", data)
	length := strconv.Itoa(len(data))
	f := newFile(compact([]int{9}, length, catalog, tree, onePage(), simple, twice, strings.Replace(twice, "/Length "+length, "/Length 9 0 R", 1)), q01)
	r, err := f.open()
	if err != nil {
		t.Fatal(err)
	}
	for id := uint32(5); id <= 6; id++ {
		v, err := r.GetObject(id)
		if err != nil {
			t.Fatal(err)
		}
		before := f.bytes
		if got, err := f.unpack(v, 2000); err != nil || !bytes.Equal(got, text) {
			t.Fatalf("object %d: %d bytes, %v", id, len(got), err)
		}
		if n := f.bytes - before; n < int64(expanded*len(data)) {
			t.Errorf("object %d: %d bytes of data count as %d", id, len(data), n)
		}
	}
}

// A document of many small parts stays far inside the bounds: 10,000 forms of their own, each drawn once.
func TestADocumentOfManyPartsIsRead(t *testing.T) {
	var forms, use strings.Builder
	objs := objects(catalog, tree, "", simple, "")
	form := flate("/Subtype /Form", "BT /F1 8 Tf (x) Tj ET")
	for i := range 10000 {
		fmt.Fprintf(&forms, "/P%d %d 0 R ", i, 10+i)
		fmt.Fprintf(&use, "q 1 0 0 1 %d %d cm /P%d Do Q ", 20+i%100*5, 20+i/100*6, i)
		objs[10+i] = form
	}
	objs[3] = strings.Replace(onePage(), "/X 7 0 R", forms.String(), 1)
	objs[5] = flate("", use.String()+shown)
	for _, stream := range []bool{false, true} {
		doc, err := Read(revised(stream, objs), q01)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(strings.Join(texts(doc)[0], ""), "x"); n != 10001 {
			t.Fatalf("%d of the forms' texts", n)
		}
	}
}

// Where an object is, is read here and not by the library: the two must agree on every file the library opens.
func TestCrossReferencesAreTheLibrarys(t *testing.T) {
	first := revision{1: catalog, 2: tree, 3: onePage(), 4: simple, 5: flate("", shown), 6: "null", 9: "(unused)", 12: "(freed)"}
	second := revision{5: flate("", "BT /F1 12 Tf 72 700 Td (second) Tj ET"), 12: "", 14: "(added)"}
	third := revision{5: flate("", "BT /F1 12 Tf 72 700 Td (third) Tj ET"), 9: ""}
	files := map[string][]byte{
		"a table":                          revised(false, first),
		"tables of three revisions":        revised(false, first, second, third),
		"a cross-reference stream":         revised(true, first),
		"streams of three revisions":       revised(true, first, second, third),
		"an object stream":                 compact([]int{4, 8}, simple, catalog, tree, onePage(), "null", flate("", shown)),
		"a table, text after the end":      append(revised(false, first), "\nsome text\n"...),
		"a table, spaces before startxref": bytes.Replace(revised(false, first), []byte("startxref\n"), []byte("startxref\n  "), 1),
	}
	for name, p := range map[string]ingesttest.PDF{"plain": {}, "compact": {Compress: true, ObjectStreams: true}, "encrypted": {Encrypt: true}, "encrypted and compact": {Encrypt: true, Compress: true, ObjectStreams: true}} {
		p.Pages = inquiry().Pages
		files[name] = p.Bytes()
	}
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			f := newFile(data, q01)
			if _, err := f.open(); err != nil {
				t.Fatal(err)
			}
			r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			theirs := reflect.ValueOf(r.Xref())
			if theirs.Len() != len(f.objects) {
				t.Fatalf("%d objects, the library has %d", len(f.objects), theirs.Len())
			}
			for id, e := range f.objects {
				x := theirs.Index(id)
				want := "nowhere"
				switch {
				case x.FieldByName("inStream").Bool():
					want = fmt.Sprint("in stream ", x.FieldByName("stream").FieldByName("id").Uint())
				case x.FieldByName("offset").Int() > 0:
					want = fmt.Sprint("at ", x.FieldByName("offset").Int(), " generation ", x.FieldByName("ptr").FieldByName("gen").Uint())
				}
				got := "nowhere"
				switch e.kind {
				case inStream:
					got = fmt.Sprint("in stream ", e.stream)
				case inFile:
					got = fmt.Sprint("at ", e.offset, " generation ", e.gen)
				}
				if got != want {
					t.Errorf("object %d %s, the library says %s", id, got, want)
				}
			}
		})
	}
	for _, stream := range []bool{false, true} {
		for i, want := range []string{"text", "second", "third"} {
			doc, err := Read(revised(stream, []revision{first, second, third}[:i+1]...), q01)
			if err != nil || !reflect.DeepEqual(texts(doc), [][]string{{want}}) {
				t.Errorf("revision %d: %v, %v", i+1, doc, err)
			}
		}
	}
}
