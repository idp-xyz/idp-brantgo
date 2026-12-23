package pdftext

import (
	"bytes"
	"fmt"
	"io"

	"github.com/digitorus/pdf"
)

// file is a PDF as the library sees it (io.ReaderAt), and the account of what reading it costs. The library bounds
// neither the cross-reference table it makes, nor what it holds of the objects it parses, nor the object streams it
// inflates: a file of 5 KB made it hold 1.6 GB. But it reads nothing except through ReadAt. So
//
//   - it is given one plain cross-reference table, made from the file's own, which is read here (xref.go);
//   - an object of an object stream has an address of its own in that table, beyond the file, where ReadAt gives its text
//     from the stream, which is inflated here and once: the library never meets an object stream;
//   - each byte it is given counts, and so does each object those bytes can become.
//
// A file past a bound is refused and stays refused: no read succeeds after it, and Read answers the refusal whatever
// became of the failed read in the library.
type file struct {
	data    []byte
	lim     Limits
	objects []entry // by object number
	end     []byte  // the table, the trailer and the end of the file the library is given
	r       *pdf.Reader

	streams map[uint32]*objectStream // object streams by number; nil for one that gives nothing, or not yet
	depth   int                      // object streams being read, one for the dictionary of another
	at      uint32                   // the object of an object stream read last
	text    []byte                   // and its text

	most      int   // of objects at once
	unpacking bool  // the data of a stream is read, not objects
	cost      int64 // of a byte that is read: more than one while a deflated stream is
	bytes     int64
	values    int64
	unpacked  int64 // bytes of object streams
	refused   *Error
}

// window is the addresses of one object of an object stream: object n has those from (n+1)*window.
const window = 1 << 32

// maxChain is how many object streams one object is looked for in, or one dictionary needs: the library's own bound.
const maxChain = 32

// What ReadAt gives at most at once, of objects and where the data of a stream begins. The library asks for 4 KiB for
// an object of 100 bytes, and for the two bytes or sixteen that say how a stream is packed; what it is given and does
// not use counts all the same.
const (
	someObjects = 64
	someData    = 16
)

// What a stream costs, in bytes, besides those it becomes. The library makes all its filters at once, a decompressor of
// 40 KB for each, and passes what one gives on to the next, which is not seen here.
const (
	maxFilters = 8
	opened     = 1 << 10 // for being opened, whatever it holds
	packed     = 4       // for a deflated byte: one of the tables of a block is more work than one of its data
	expanded   = 1032    // for a deflated byte whose result goes to another filter: the most bytes it becomes
)

func newFile(data []byte, lim Limits) *file {
	return &file{data: data, lim: lim, most: 4 << 10, cost: 1, streams: map[uint32]*objectStream{}}
}

// open reads the cross-reference data and has the library open the file.
func (f *file) open() (*pdf.Reader, error) {
	trailer, ok := f.crossReferences()
	if !ok {
		return nil, &Error{Reason: ReasonType}
	}
	// The library looks for the end of the file in its last 64 KiB: they are all in end.
	b := bytes.NewBuffer(bytes.Repeat([]byte{'\n'}, 64<<10))
	at := int64(len(f.objects)+1)*window + int64(b.Len())
	fmt.Fprintf(b, "xref\n0 %d\n", len(f.objects))
	for i, e := range f.objects {
		switch e.kind {
		case inFile:
			fmt.Fprintf(b, "%d %d n\n", e.offset, e.gen)
		case inStream:
			fmt.Fprintf(b, "%d 0 n\n", int64(i+1)*window)
		default:
			b.WriteString("0 0 f\n")
		}
	}
	fmt.Fprintf(b, "trailer\n<< /Size %d", len(f.objects))
	for _, key := range []string{"Root", "Encrypt", "ID"} {
		if o, ok := trailer[key]; ok {
			b.WriteString(" /" + key + " ")
			o.write(b)
		}
	}
	fmt.Fprintf(b, " >>\nstartxref\n%d\n%%%%EOF\n", at)
	f.end = b.Bytes()
	r, err := pdf.NewReader(f, int64(len(f.objects)+1)*window+int64(len(f.end)))
	f.r, f.most = r, someObjects
	return r, err
}

// ReadAt gives the library the bytes at an address, and counts them. It gives its parser fewer than asked for, without
// an error, which io.SectionReader passes on.
func (f *file) ReadAt(p []byte, off int64) (int, error) {
	if f.refused != nil {
		return 0, f.refused
	}
	if off < 0 {
		return 0, io.ErrUnexpectedEOF
	}
	text := f.data
	n := off / window
	switch {
	case n == 0:
	case n > int64(len(f.objects)):
		text = f.end
	case f.unpacking:
		return 0, io.ErrUnexpectedEOF // no stream lies in an object stream
	default:
		text = f.compressed(uint32(n - 1))
	}
	if off %= window; off >= int64(len(text)) {
		return 0, io.EOF
	}
	text = text[off:]
	switch {
	case n > int64(len(f.objects)): // made here, and as long as the objects are many
		return copy(p, text), nil
	case f.unpacking:
		f.spend(copy(p, text)*int(f.cost), 0)
	default:
		text = text[:min(len(text), f.most)]
		f.spend(copy(p, text)*int(f.cost), values(text[:min(len(p), len(text))]))
	}
	if f.refused != nil {
		return 0, f.refused
	}
	return min(len(p), len(text)), nil
}

// spend adds to the account and reports whether it is within the bounds.
func (f *file) spend(bytes, values int) bool {
	f.bytes += int64(bytes)
	f.values += int64(values)
	switch {
	case f.refused != nil:
	case f.bytes > f.lim.MaxBytes:
		f.refuse(ReasonBytes, f.bytes, f.lim.MaxBytes)
	case f.values > int64(f.lim.MaxObjects):
		f.refuse(ReasonObjects, f.values, int64(f.lim.MaxObjects))
	}
	return f.refused == nil
}

func (f *file) refuse(reason Reason, actual, max int64) {
	if f.refused == nil {
		f.refused = &Error{Reason: reason, Actual: actual, Max: max, AtLeast: true}
	}
}

// values is an upper bound of what the library holds for parsing b, in objects of 128 bytes: one for each token that
// can start in it, and what an array and a dictionary make room for at once, eight more; or one for every 64 bytes,
// which a string can be.
func values(b []byte) int {
	n, word := 0, false
	for _, c := range b {
		switch {
		case isWhite(c):
			word = false
		case isDelim(c):
			word = false
			switch c {
			case '[':
				n += 9
			case '<': // a dictionary opens with two
				n += 5
			default:
				n++
			}
		case !word:
			word = true
			n++
		}
	}
	return max(n, len(b)/64)
}

// unpack returns the decompressed data of a stream, or one byte more than max of it.
func (f *file) unpack(v pdf.Value, max int64) ([]byte, error) {
	each, ok := f.filters(v)
	if !ok {
		return nil, errSyntax
	}
	most, cost := f.most, f.cost // of the stream that needs an object of v, if v is an object stream
	defer func() { f.most, f.cost, f.unpacking = most, cost, false }()
	f.most, f.cost = someData, each
	rc := v.Reader()
	f.unpacking = true
	data, err := io.ReadAll(io.LimitReader(rc, min(max, f.lim.MaxBytes-f.bytes)+1))
	if !f.spend(opened+len(data), 0) {
		return nil, f.refused
	}
	return data, err
}

// filters returns what a byte of a stream's data costs, and counts the rows that its predictors make room for; ok is
// false when the library must not make its filters.
func (f *file) filters(v pdf.Value) (cost int64, ok bool) {
	filter, parms := v.Key("Filter"), v.Key("DecodeParms")
	n := 1
	if filter.Kind() == pdf.Array {
		n = filter.Len()
	}
	if n > maxFilters {
		return 0, false
	}
	cost = 1
	for i := range n {
		name, p := filter, parms
		if filter.Kind() == pdf.Array {
			name = filter.Index(i)
		}
		if parms.Kind() == pdf.Array {
			p = parms.Index(i)
		}
		if name.Name() != "FlateDecode" {
			continue
		}
		switch {
		case i < n-1:
			cost = min(cost*expanded, f.lim.MaxBytes)
		case cost == 1:
			cost = packed
		}
		if columns := p.Key("Columns").Int64(); columns > 0 && !p.Key("Predictor").IsNull() {
			f.spend(2*int(min(columns, f.lim.MaxBytes)), 0)
		}
	}
	return cost, f.refused == nil
}

// objectStream is an object stream as it is held once it is read.
type objectStream struct {
	text     []byte
	n, first int    // the objects it says it holds, and where the first begins
	extends  uint32 // the object stream it extends, 0 for none
}

// compressed returns the text of an object of an object stream, up to the stream's end: its parser stops where the
// object does. Without one it is nil, and the object null, as any reference to nothing.
func (f *file) compressed(id uint32) []byte {
	if f.at == id && f.text != nil {
		return f.text
	}
	s := f.objects[id].stream
	for range maxChain {
		o := f.objectStream(s)
		if o == nil {
			return nil
		}
		if text := f.find(o, id); text != nil {
			f.at, f.text = id, text
			return text
		}
		s = o.extends
	}
	return nil
}

// find returns the text of an object from the first place the header of an object stream gives for its number.
func (f *file) find(o *objectStream, id uint32) []byte {
	l := &lexer{b: o.text}
	defer func() { f.spend(l.pos, 0) }()
	for range o.n {
		number, ok := l.integer()
		at, ok2 := l.integer()
		if !ok || !ok2 {
			return nil
		}
		if number == int64(id) {
			if at += int64(o.first); at < 0 || at >= int64(len(o.text)) {
				return nil
			}
			return o.text[at:]
		}
	}
	return nil
}

// objectStream returns an object stream, inflated within MaxObjectStreamBytes for all of them.
func (f *file) objectStream(id uint32) *objectStream {
	if o, ok := f.streams[id]; ok {
		return o
	}
	if f.r == nil || f.depth == maxChain || int64(id) >= int64(len(f.objects)) || f.objects[id].kind != inFile {
		return nil
	}
	f.streams[id] = nil // what its own dictionary finds, if it needs itself
	f.depth++
	defer func() { f.depth-- }()
	v, err := f.r.GetObject(id)
	if err != nil || v.Kind() != pdf.Stream || v.Key("Type").Name() != "ObjStm" {
		return nil
	}
	o := &objectStream{n: int(v.Key("N").Int64()), first: int(v.Key("First").Int64())}
	if ext := v.Key("Extends"); ext.Kind() == pdf.Stream {
		o.extends = ext.GetPtr().GetID()
	}
	o.text, err = f.unpack(v, f.lim.MaxObjectStreamBytes-f.unpacked)
	if f.unpacked += int64(len(o.text)); f.unpacked > f.lim.MaxObjectStreamBytes {
		f.refuse(ReasonObjectStreams, f.unpacked, f.lim.MaxObjectStreamBytes)
	}
	if o.first <= 0 || f.refused != nil {
		return nil
	}
	if err == nil { // of a damaged stream, what comes before the damage can be read
		o.text = append(o.text, "\nendobj\n"...)
	}
	f.streams[id] = o
	return o
}
