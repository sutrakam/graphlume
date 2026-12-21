package auditfile

// The audit log's hash chain.
//
// With Options.Chain set, every JSON line the writer appends carries
// "chain_v" (the chain format, 1) and "prev": the hex sha256 of the line
// before it in the log, as written and without its newline. Editing a line
// changes its hash, so the line after it no longer points to it; removing
// one leaves the line after it pointing to a line that is gone.
//
// Rotation seals the file: before the rename, a seal line is appended whose
// "file_sha256" is the hash of everything before it and whose "sig" is an
// HMAC of that hash under Options.ChainKey. The new file's first line points
// to the seal ("prev") and names the file it is in ("prev_file"), so a
// rotated file that goes missing is named by the file after it.
//
// The chain covers what is in the files. Lines removed from the end of the
// live log leave nothing after them to notice, so after every write the writer
// also records the hash of the last line it wrote in a head file beside the
// log (<log>.head), signed like a seal. Verify checks that the chain ends at
// that line. The chain and the head file came in the same release, and the
// writer records the head after every write, so a chained log without one
// had it removed: its end cannot be checked, which verify reports as a
// problem rather than as intact.

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

// ChainVersion is the chain format the writer produces and Verify reads.
const ChainVersion = 1

// SealEvent is the "event" of the line that seals a rotated file.
const SealEvent = "audit_chain_seal"

// sealSigPrefix names the signature's algorithm in the seal's "sig".
const sealSigPrefix = "hmac-sha256:"

// headSuffix names the head file: the log's path with it appended.
const headSuffix = ".head"

// headRecord is the head file's content.
type headRecord struct {
	ChainV int    `json:"chain_v"`
	Last   string `json:"last"`
	Sig    string `json:"sig,omitempty"`
}

// headSig is the head file's signature over the last line's hash.
func headSig(key []byte, last string) string {
	m := hmac.New(sha256.New, key)
	_, _ = io.WriteString(m, "graphlume audit head v1\n"+last)
	return sealSigPrefix + hex.EncodeToString(m.Sum(nil))
}

// lastLineHash is the hash of the last non-empty line of out, the bytes a
// write appended; ok is false when out holds none.
func lastLineHash(out []byte) (string, bool) {
	trimmed := bytes.TrimRight(out, "\n")
	if len(trimmed) == 0 {
		return "", false
	}
	if i := bytes.LastIndexByte(trimmed, '\n'); i >= 0 {
		trimmed = trimmed[i+1:]
	}
	return lineHash(trimmed), true
}

// writeHead records last as the line the log ends at. It replaces the head
// file whole (a temporary file renamed over it), so a reader sees the old
// record or the new one. The caller holds the lock.
func (w *Writer) writeHead(last string) error {
	rec := headRecord{ChainV: ChainVersion, Last: last}
	if len(w.opts.ChainKey) > 0 {
		rec.Sig = headSig(w.opts.ChainKey, last)
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	head := w.path + headSuffix
	tmp := head + ".tmp"
	if err := os.WriteFile(tmp, append(body, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, head); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// lineHash is the chain's hash of one line, without its newline.
func lineHash(line []byte) string {
	s := sha256.Sum256(line)
	return hex.EncodeToString(s[:])
}

// sealSig is the seal's signature over the file's hash and the seal's own
// link, so neither can be swapped without the key.
func sealSig(key []byte, fileHash, prev string) string {
	m := hmac.New(sha256.New, key)
	_, _ = io.WriteString(m, "graphlume audit seal v1\n"+fileHash+"\n"+prev)
	return sealSigPrefix + hex.EncodeToString(m.Sum(nil))
}

// chainLink is what the next line written points to.
type chainLink struct {
	prev     string // hash of the line before; empty at the start of a chain
	prevFile string // set on a file's first line: the rotated file before it
}

// chainHead is the link for the next line of the log: the last line of the
// log, or, when the log is empty, the last line of the newest rotated file.
// The caller holds the lock.
func (w *Writer) chainHead() (chainLink, error) {
	line, ok, err := lastLine(w.path)
	if err != nil {
		return chainLink{}, err
	}
	if ok {
		return chainLink{prev: lineHash(line)}, nil
	}
	bs := w.backups()
	if len(bs) == 0 {
		return chainLink{}, nil
	}
	newest := bs[len(bs)-1].path
	line, ok, err = lastLine(newest)
	if err != nil || !ok {
		return chainLink{}, err
	}
	return chainLink{prev: lineHash(line), prevFile: filepath.Base(newest)}, nil
}

// chainLines returns p with a link added to each JSON object line. A line
// that is not a JSON object is written as it is; it still counts as the line
// the next one points to.
func chainLines(p []byte, link chainLink) []byte {
	segs := bytes.Split(p, []byte("\n"))
	out := make([]byte, 0, len(p)+len(segs)*96)
	for i, seg := range segs {
		if i > 0 {
			out = append(out, '\n')
		}
		if len(seg) == 0 {
			continue
		}
		if len(seg) >= 2 && seg[0] == '{' && seg[len(seg)-1] == '}' {
			seg = linkLine(seg, link)
		}
		out = append(out, seg...)
		link = chainLink{prev: lineHash(seg)}
	}
	return out
}

// linkLine puts the chain fields first in a JSON object line.
func linkLine(obj []byte, link chainLink) []byte {
	var b bytes.Buffer
	b.WriteString(`{"chain_v":` + strconv.Itoa(ChainVersion) + `,"prev":"` + link.prev + `"`)
	if link.prevFile != "" {
		pf, _ := json.Marshal(link.prevFile)
		b.WriteString(`,"prev_file":`)
		b.Write(pf)
	}
	rest := obj[1:]
	if len(bytes.TrimSpace(rest)) > 1 { // not "{}"
		b.WriteByte(',')
	}
	b.Write(rest)
	return b.Bytes()
}

// seal appends the seal line to the log before it is rotated. The caller
// holds the lock.
func (w *Writer) seal() error {
	f, err := os.Open(filepath.Clean(w.path))
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	_ = f.Close()
	if err != nil {
		return err
	}
	fileHash := hex.EncodeToString(h.Sum(nil))
	link, err := w.chainHead()
	if err != nil {
		return err
	}
	seal := map[string]any{"event": SealEvent, "file_sha256": fileHash}
	if len(w.opts.ChainKey) > 0 {
		seal["sig"] = sealSig(w.opts.ChainKey, fileHash, link.prev)
	}
	body, err := json.Marshal(seal)
	if err != nil {
		return err
	}
	line := linkLine(body, link)
	sealHash := lineHash(line)
	if tornTail(w.path) {
		line = append([]byte{'\n'}, line...)
	}
	out, err := openLog(w.path)
	if err != nil {
		return err
	}
	_, werr := out.Write(append(line, '\n'))
	if err := errors.Join(werr, out.Close()); err != nil {
		return err
	}
	return w.writeHead(sealHash)
}

// lastLine is the log's last non-empty line, without its newline; ok is false
// for a log that is empty or missing.
func lastLine(path string) (line []byte, ok bool, err error) {
	f, err := os.Open(filepath.Clean(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	const chunk = 4096
	var tail []byte
	for off := fi.Size(); off > 0; {
		n := int64(chunk)
		if off < n {
			n = off
		}
		off -= n
		buf := make([]byte, n)
		if _, err := f.ReadAt(buf, off); err != nil {
			return nil, false, err
		}
		tail = append(buf, tail...)
		trimmed := bytes.TrimRight(tail, "\n")
		if i := bytes.LastIndexByte(trimmed, '\n'); i >= 0 {
			return trimmed[i+1:], true, nil
		}
		if off == 0 && len(trimmed) > 0 {
			return trimmed, true, nil
		}
	}
	return nil, false, nil
}

// ChainStatus is Verify's verdict.
type ChainStatus string

const (
	// ChainOK: every chained line links to the one before it and every seal
	// holds.
	ChainOK ChainStatus = "ok"
	// ChainUnchained: the log has no chained line; it was written before the
	// chain existed. Nothing can be said about tampering either way.
	ChainUnchained ChainStatus = "unchained"
	// ChainBroken: a link, a seal or a file is wrong or missing.
	ChainBroken ChainStatus = "broken"
)

// ChainProblem is one place the chain does not hold.
type ChainProblem struct {
	File    string `json:"file"`              // the file it is in (base name)
	Line    int    `json:"line"`              // 1-based; 0 for the file as a whole
	Missing string `json:"missing,omitempty"` // a rotated file the chain needs that is not there
	Message string `json:"message"`
}

// VerifiedFile is one file Verify read.
type VerifiedFile struct {
	Name   string `json:"name"`
	Lines  int    `json:"lines"`
	Sealed bool   `json:"sealed"`
}

// VerifyReport is what Verify found.
type VerifyReport struct {
	Files     []VerifiedFile `json:"files"`
	Chained   int            `json:"chained_lines"`
	Unchained int            `json:"unchained_lines"`
	// Unreadable lines are not JSON: a writer that stopped mid-line. The next
	// line's link still covers them.
	Unreadable int `json:"unreadable_lines,omitempty"`
	// SealsChecked is how many seal signatures were checked against the key;
	// UnsignedSeals have none to check; with a key each is also a problem.
	SealsChecked  int `json:"seals_checked"`
	UnsignedSeals int `json:"unsigned_seals,omitempty"`
	// StartsAfter is the rotated file the oldest file present points back to
	// when it is gone: removed by retention, or deleted.
	StartsAfter string `json:"starts_after,omitempty"`
	// HeadChecked says the log's end was checked against the head file the
	// writer keeps; false for a log with no chained line.
	HeadChecked bool           `json:"head_checked"`
	Problems    []ChainProblem `json:"problems,omitempty"`
}

// Status is the verdict.
func (r VerifyReport) Status() ChainStatus {
	switch {
	case len(r.Problems) > 0:
		return ChainBroken
	case r.Chained == 0:
		return ChainUnchained
	}
	return ChainOK
}

// chainFields are the chain's fields of a line.
type chainFields struct {
	ChainV   *int    `json:"chain_v"`
	Prev     *string `json:"prev"`
	PrevFile string  `json:"prev_file"`
	Event    string  `json:"event"`
	FileHash string  `json:"file_sha256"`
	Sig      string  `json:"sig"`
}

// Verify walks the chain through the log at path and its rotated files,
// oldest first. key checks the seals' signatures; nil leaves them unchecked.
func Verify(path string, key []byte) (VerifyReport, error) {
	w := &Writer{path: path}
	var files []string
	for _, b := range w.backups() {
		files = append(files, b.path)
	}
	live := true
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		live = false
	} else if err != nil {
		return VerifyReport{}, err
	}
	if live {
		files = append(files, path)
	}
	if len(files) == 0 {
		return VerifyReport{}, fmt.Errorf("audit log %s: %w", path, os.ErrNotExist)
	}
	v := &verifier{key: key, present: map[string]bool{}}
	for _, f := range files {
		v.present[filepath.Base(f)] = true
	}
	for i, f := range files {
		if err := v.file(f, live && i == len(files)-1); err != nil {
			return VerifyReport{}, err
		}
	}
	if err := v.head(path); err != nil {
		return VerifyReport{}, err
	}
	return v.rep, nil
}

// head checks that the chain ends at the line the writer last recorded in
// the head file; HeadChecked says whether it was. A log with no chained line
// has no head file to check. A chained one without it is a problem: removing
// the head file would otherwise hide lines removed from the log's end.
func (v *verifier) head(path string) error {
	b, err := os.ReadFile(filepath.Clean(path + headSuffix))
	if errors.Is(err, os.ErrNotExist) {
		if v.started {
			name := filepath.Base(path)
			v.problem(name, 0, "", name+headSuffix+" is missing, so where the log ends cannot be checked: lines may have been removed from its end")
		}
		return nil
	}
	if err != nil {
		return err
	}
	name := filepath.Base(path)
	var rec headRecord
	if json.Unmarshal(bytes.TrimSpace(b), &rec) != nil || rec.ChainV != ChainVersion || rec.Last == "" {
		v.problem(name, 0, "", name+headSuffix+" is not a head record this GraphLume reads: it was edited or replaced")
		return nil //nolint:nilerr // reported as a problem of the file
	}
	v.rep.HeadChecked = true
	switch {
	case v.key == nil:
	case rec.Sig == "":
		v.problem(name, 0, "", name+headSuffix+" carries no signature, so it cannot show where the log ends")
	case !hmac.Equal([]byte(rec.Sig), []byte(headSig(v.key, rec.Last))):
		v.problem(name, 0, "", name+headSuffix+" is not signed with this machine's audit key")
	}
	if rec.Last != v.last {
		v.problem(name, 0, "", "the log does not end at the line the writer last wrote: lines were removed from its end, or added after it outside the writer")
	}
	return nil
}

type verifier struct {
	key      []byte
	present  map[string]bool
	rep      VerifyReport
	last     string // hash of the line before
	lastFile string // base name of the file read before
	started  bool   // a chained line has been read
}

func (v *verifier) problem(file string, line int, missing, msg string) {
	v.rep.Problems = append(v.rep.Problems, ChainProblem{File: file, Line: line, Missing: missing, Message: msg})
}

// file walks one file. A rotated file (not live) must end in its seal.
func (v *verifier) file(path string, live bool) error {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	name := filepath.Base(path)
	vf := VerifiedFile{Name: name}
	r := bufio.NewReader(f)
	h := sha256.New() // the file's bytes before the current line
	n, chainedInFile, lastWasSeal := 0, false, false
	for {
		raw, rerr := r.ReadBytes('\n')
		if len(raw) > 0 {
			line := bytes.TrimSuffix(raw, []byte("\n"))
			n++
			if len(line) > 0 {
				lastWasSeal = false
				var cf chainFields
				switch {
				case json.Unmarshal(line, &cf) != nil:
					v.rep.Unreadable++
				case cf.ChainV == nil:
					v.rep.Unchained++
					if v.started {
						// The writer links every line once the chain has
						// started; a line without a link was put there by
						// something else.
						v.problem(name, n, "", fmt.Sprintf("%s:%d carries no chain link although lines before it do: it was inserted or replaced outside the writer", name, n))
					}
				default:
					chainedInFile = true
					v.rep.Chained++
					v.link(name, n, vf.Lines == 0, cf)
					v.started = true
					if cf.Event == SealEvent {
						lastWasSeal = true
						vf.Sealed = true
						v.checkSeal(name, n, cf, hex.EncodeToString(h.Sum(nil)))
					}
				}
				vf.Lines++
				v.last = lineHash(line)
			}
			h.Write(raw)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if !live && chainedInFile && !lastWasSeal {
		v.problem(name, n, "", name+" was rotated but does not end in its seal: lines were removed from its end, or the seal was")
	}
	v.rep.Files = append(v.rep.Files, vf)
	v.lastFile = name
	return nil
}

// link checks one chained line's link to the line before it.
func (v *verifier) link(file string, n int, first bool, cf chainFields) {
	if cf.ChainV != nil && *cf.ChainV != ChainVersion {
		v.problem(file, n, "", "chain version "+strconv.Itoa(*cf.ChainV)+" is not one this GraphLume reads")
		return
	}
	prev := derefPrev(cf)
	if first && cf.PrevFile != "" && cf.PrevFile != v.lastFile {
		switch {
		case v.present[cf.PrevFile]:
			v.problem(file, n, "", fmt.Sprintf("%s:%d points back to %s, which is not the file before it", file, n, cf.PrevFile))
		case v.lastFile == "":
			// The oldest file present starts after one that is gone.
			v.rep.StartsAfter = cf.PrevFile
		default:
			v.problem(file, n, cf.PrevFile, fmt.Sprintf("%s is missing: the chain breaks between %s and %s:%d, which points back to it",
				cf.PrevFile, v.lastFile, file, n))
		}
		return
	}
	if !v.started && v.lastFile == "" && v.last == "" && prev == "" {
		return // the start of the chain
	}
	// Otherwise the line points to the one before it, which may be an older,
	// unchained line the chain starts after.
	if prev != v.last {
		v.problem(file, n, "", fmt.Sprintf("%s:%d does not point to the line before it: a line was edited, removed or inserted before it", file, n))
	}
}

// checkSeal checks a seal's file hash and, with a key, its signature.
func (v *verifier) checkSeal(file string, n int, cf chainFields, before string) {
	if cf.FileHash != before {
		v.problem(file, n, "", fmt.Sprintf("the seal at %s:%d does not match the file's contents before it: the file was changed after it was sealed", file, n))
	}
	switch {
	case cf.Sig == "":
		v.rep.UnsignedSeals++
		if v.key != nil {
			// With a key, a seal without a signature proves nothing: anyone
			// can edit a file, re-hash the links and drop the "sig".
			v.problem(file, n, "", fmt.Sprintf("the seal at %s:%d carries no signature, so it cannot show the file is unedited", file, n))
		}
	case v.key == nil:
	case hmac.Equal([]byte(cf.Sig), []byte(sealSig(v.key, cf.FileHash, derefPrev(cf)))):
		v.rep.SealsChecked++
	default:
		v.problem(file, n, "", fmt.Sprintf("the seal at %s:%d is not signed with this machine's audit key", file, n))
	}
}

// derefPrev is the line's "prev"; empty when it has none.
func derefPrev(cf chainFields) string {
	if cf.Prev == nil {
		return ""
	}
	return *cf.Prev
}
