package pdftext

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
)

// entry is what the cross-reference data says of an object number.
type entry struct {
	offset int64  // of an object in the file
	stream uint32 // the object stream that holds the object
	gen    uint16
	kind   entryKind
}

type entryKind uint8

const (
	unlisted entryKind = iota
	free               // listed, and nowhere
	inFile
	inStream
)

// crossReferences reads the file's cross-reference data into f.objects, and returns the newest trailer. It reads what
// the library reads, and as the library does (ISO 32000-1 7.5.4 to 7.5.8): from the last startxref the newest section
// first, an object where the newest section that lists it has it; tables or streams, not both in one file; the
// /XRefStm of a hybrid file is passed over. The library makes its table as long as the highest object number, which a
// file of 600 bytes can set to eight million; here MaxObjects bounds the number.
func (f *file) crossReferences() (map[string]obj, bool) {
	at, ok := f.startxref()
	if !ok {
		return nil, false
	}
	var trailer map[string]obj
	var table bool
	size := int64(0)
	seen := map[int64]bool{}
	for {
		if at < 0 || at >= int64(len(f.data)) || seen[at] {
			return nil, false
		}
		seen[at] = true
		l := &lexer{b: f.data, pos: int(at), file: true, max: f.lim.MaxObjects}
		first, err := l.object(0)
		isTable := first.is("xref")
		if err != nil || !isTable && first.k != kNum || trailer != nil && isTable != table {
			return nil, false
		}
		var dict map[string]obj
		if isTable {
			dict, ok = f.table(l)
		} else {
			dict, ok = f.crossReferenceStream(l)
		}
		if l.held > l.max {
			f.refuse(ReasonObjects, int64(l.held), int64(l.max))
		}
		if f.spend(l.pos-int(at), 0); !ok || f.refused != nil {
			return nil, false
		}
		n, ok := dict["Size"].integer()
		if trailer == nil {
			if !ok || n < 0 {
				return nil, false
			}
			trailer, table, size = dict, isTable, n
		} else if !table && n > size {
			return nil, false
		}
		prev, more := dict["Prev"]
		if !more || prev.k == kNull {
			break
		}
		if at, ok = prev.integer(); !ok {
			return nil, false
		}
	}
	if table && size < int64(len(f.objects)) {
		f.objects = f.objects[:size]
	}
	return trailer, true
}

// startxref returns where the newest section is: the number after the last line startxref, in the 200 bytes before the
// last %%EOF.
func (f *file) startxref() (int64, bool) {
	eof := bytes.LastIndex(f.data, []byte("%%EOF"))
	if eof < 0 {
		return 0, false
	}
	const word = "startxref"
	from := max(eof+len("%%EOF")-200, 0)
	tail := f.data[from : eof+len("%%EOF")]
	line := func(i int) bool { return tail[i] == '\n' || tail[i] == '\r' }
	for end := len(tail); ; {
		i := bytes.LastIndex(tail[:end], []byte(word))
		if i <= 0 {
			return 0, false
		}
		if i+len(word) < len(tail) && line(i-1) && line(i+len(word)) {
			return (&lexer{b: f.data, pos: from + i + len(word)}).integer()
		}
		end = i
	}
}

// entry returns the place for object number id; ok is false for a number no file has, or past the bound.
func (f *file) entry(id int64) (e *entry, ok bool) {
	if id < 0 {
		return nil, false
	}
	if id >= int64(f.lim.MaxObjects) {
		f.refuse(ReasonObjects, id+1, int64(f.lim.MaxObjects))
		return nil, false
	}
	for int64(len(f.objects)) <= id {
		f.objects = append(f.objects, entry{})
	}
	return &f.objects[id], true
}

// put lists an object in the file, if no newer section did.
func (e *entry) put(offset, gen int64, in *file) {
	*e = entry{kind: free}
	if offset > 0 && offset < int64(len(in.data)) {
		*e = entry{kind: inFile, offset: offset, gen: uint16(gen)}
	}
}

// table reads a cross-reference table after its keyword, and the trailer. The table's free entries say nothing of
// older sections, as in the library.
func (f *file) table(l *lexer) (map[string]obj, bool) {
	for {
		o, err := l.object(0)
		if err != nil {
			return nil, false
		}
		if o.is("trailer") {
			t, err := l.object(0)
			return t.dict, err == nil && t.k == kDict
		}
		start, ok := o.integer()
		n, ok2 := l.integer()
		if !ok || !ok2 {
			return nil, false
		}
		for i := int64(0); i < n; i++ {
			offset, ok := l.integer()
			gen, ok2 := l.integer()
			use, err := l.object(0)
			if !ok || !ok2 || err != nil || !use.is("n") && !use.is("f") {
				return nil, false
			}
			e, ok := f.entry(start + i)
			if !ok {
				return nil, false
			}
			if use.is("n") && offset != 0 && e.kind == unlisted {
				e.put(offset, gen, f)
			}
		}
	}
}

// crossReferenceStream reads a cross-reference stream after its object number, and returns its dictionary.
func (f *file) crossReferenceStream(l *lexer) (map[string]obj, bool) {
	_, ok := l.integer()
	def, err := l.object(0)
	o, err2 := l.object(0)
	word, err3 := l.object(0)
	if !ok || err != nil || err2 != nil || err3 != nil || !def.is("obj") || o.k != kDict || !word.is("stream") {
		return nil, false
	}
	d := o.dict
	if t := d["Type"]; t.k != kName || t.s != "XRef" || !l.endOfLine() {
		return nil, false
	}
	length, _ := d["Length"].integer()
	data, ok := decoded(l.b[l.pos:l.pos+int(min(max(length, 0), int64(len(l.b)-l.pos)))], d)
	if !ok || len(d["W"].arr) != 3 {
		return nil, false
	}
	var width [3]int
	all := 0
	for i, w := range d["W"].arr {
		n, ok := w.integer()
		if !ok || n < 0 || n > 8 {
			return nil, false
		}
		width[i] = int(n)
		all += int(n)
	}
	index := d["Index"].arr
	if d["Index"].k == kNull {
		index = []obj{{k: kNum}, d["Size"]}
	}
	if all == 0 || len(index)%2 != 0 {
		return nil, false
	}
	row := make([]byte, all)
	for ; len(index) > 0; index = index[2:] {
		start, ok := index[0].integer()
		n, ok2 := index[1].integer()
		if !ok || !ok2 {
			return nil, false
		}
		for i := int64(0); i < n; i++ {
			if _, err := io.ReadFull(data, row); err != nil || !f.spend(all, 0) {
				return nil, false
			}
			kind, a, b := int64(1), field(row[width[0]:width[0]+width[1]]), field(row[width[0]+width[1]:])
			if width[0] > 0 {
				kind = field(row[:width[0]])
			}
			e, ok := f.entry(start + i)
			if !ok {
				return nil, false
			}
			switch {
			case e.kind != unlisted:
			case kind == 0:
				e.kind = free
			case kind == 1:
				e.put(a, b, f)
			case kind == 2:
				*e = entry{kind: inStream, stream: uint32(a)}
			}
		}
	}
	return d, true
}

// field reads a field of a cross-reference stream's entry: big-endian, 0 for one of no width.
func field(b []byte) int64 {
	n := int64(0)
	for _, c := range b {
		n = n<<8 | int64(c)
	}
	return n
}

// decoded reads the data of a cross-reference stream as the library does: plain, or deflated, with the PNG Up
// predictor or none.
func decoded(data []byte, d map[string]obj) (io.Reader, bool) {
	filter, parms := d["Filter"], d["DecodeParms"]
	if filter.k == kArray {
		if len(filter.arr) != 1 {
			return bytes.NewReader(data), len(filter.arr) == 0
		}
		if filter = filter.arr[0]; parms.k == kArray && len(parms.arr) > 0 {
			parms = parms.arr[0]
		}
	}
	if filter.k == kNull {
		return bytes.NewReader(data), true
	}
	z, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil || filter.k != kName || filter.s != "FlateDecode" {
		return nil, false
	}
	if parms.dict["Predictor"].k == kNull {
		return z, true
	}
	predictor, _ := parms.dict["Predictor"].integer()
	columns, _ := parms.dict["Columns"].integer()
	if predictor != 12 || columns < 1 || columns > 1<<10 {
		return nil, false
	}
	return &up{r: z, row: make([]byte, 1+columns), last: make([]byte, 1+columns)}, true
}

// up undoes the PNG Up predictor: a row is its tag, 2, and the differences to the row before.
type up struct {
	r         io.Reader
	row, last []byte
	left      []byte // of last, not yet read
}

func (u *up) Read(p []byte) (int, error) {
	if len(u.left) == 0 {
		if _, err := io.ReadFull(u.r, u.row); err != nil {
			return 0, err
		}
		if u.row[0] != 2 {
			return 0, errSyntax
		}
		for i, c := range u.row {
			u.last[i] += c
		}
		u.left = u.last[1:]
	}
	n := copy(p, u.left)
	u.left = u.left[n:]
	return n, nil
}

// write writes an object of the trailer in its plainest form, so that the library reads what was read here.
func (o obj) write(b *bytes.Buffer) {
	switch o.k {
	case kBool:
		fmt.Fprint(b, o.b)
	case kNum:
		b.WriteString(strconv.FormatFloat(o.num, 'f', -1, 64))
	case kStr:
		fmt.Fprintf(b, "<%x>", o.s)
	case kRef:
		b.WriteString(o.s)
	case kName:
		b.WriteByte('/')
		for _, c := range []byte(o.s) {
			fmt.Fprintf(b, "#%02x", c)
		}
	case kArray:
		b.WriteString("[ ")
		for _, x := range o.arr {
			x.write(b)
			b.WriteByte(' ')
		}
		b.WriteByte(']')
	case kDict:
		b.WriteString("<< ")
		for _, key := range slices.Sorted(maps.Keys(o.dict)) {
			obj{k: kName, s: key}.write(b)
			b.WriteByte(' ')
			o.dict[key].write(b)
			b.WriteByte(' ')
		}
		b.WriteString(">>")
	default:
		b.WriteString("null")
	}
}
