package sender

import (
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gokrazy/rsync/internal/log"
	"github.com/gokrazy/rsync/internal/rsyncopts"
	"github.com/gokrazy/rsync/internal/rsyncos"
	"github.com/gokrazy/rsync/internal/rsyncwire"
	"github.com/google/go-cmp/cmp"
)

// longSource is a FileSource backed by an in-memory file system (this test
// file stands on its own, without the helpers of the other patches).
type longSource struct{ fstest.MapFS }

func (m longSource) FS() fs.FS                       { return m.MapFS }
func (m longSource) Open(string) (File, error)       { return nil, fs.ErrInvalid }
func (m longSource) Readlink(string) (string, error) { return "", fs.ErrInvalid }
func (m longSource) Close() error                    { return nil }

// TestWalkSkipsTooLongNames: a name of MaxNameLen bytes or more (the
// receiving rsync would abort the transfer) is left out, a directory with
// everything below it, and counted as an I/O error; shorter ones still go.
func TestWalkSkipsTooLongNames(t *testing.T) {
	osenv := &rsyncos.Env{Stdout: nopClose(io.Discard), Stderr: nopClose(io.Discard)}
	pc := rsyncopts.NewContext(rsyncopts.NewOptionsWithGokrazyDefaults(osenv))
	if err := pc.ParseArguments(osenv, []string{"--server", "--sender", "-r", ".", "."}); err != nil {
		t.Fatal(err)
	}
	st := &Transfer{
		Logger: log.New(io.Discard),
		Opts:   pc.Options,
		Env:    osenv,
		Conn:   &rsyncwire.Conn{Writer: nopClose(io.Discard)},
	}
	long := strings.Repeat("d", 200)
	deep := strings.Join([]string{long, long, long, long, long, long}, "/") // 1205 bytes
	okName := strings.Repeat("f", MaxNameLen-1)                             // 1023: still goes
	var errs []error
	var fl fileList
	sw := &scopedWalker{
		st:       st,
		ioError:  func(err error) { errs = append(errs, err) },
		conn:     st.Conn,
		fec:      &rsyncwire.Buffer{},
		excl:     &filterRuleList{},
		uidMap:   make(map[int32]string),
		gidMap:   make(map[int32]string),
		fileList: &fl,
		source: longSource{fstest.MapFS{
			"hello":            {Data: []byte("world"), Mode: 0644},
			okName:             {Data: []byte("x"), Mode: 0644},
			deep + "/x":        {Data: []byte("x"), Mode: 0644},
			deep + "/sub/file": {Data: []byte("x"), Mode: 0644},
		}},
		requested: ".",
		subdir:    ".",
	}
	if err := sw.walk(); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fl.Files {
		got = append(got, f.path)
	}
	want := []string{".", long, long + "/" + long, long + "/" + long + "/" + long, strings.Join([]string{long, long, long, long}, "/"),
		strings.Join([]string{long, long, long, long, long}, "/"), okName, "hello"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("file list: diff (-want +got):\n%s", diff)
	}
	var e nameTooLongError
	if len(errs) != 1 || !errors.As(errs[0], &e) || e.name != deep {
		t.Errorf("I/O errors: %v (want one, for the 1205-byte directory)", errs)
	}
}
