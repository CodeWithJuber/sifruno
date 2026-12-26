package mailcopy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"
)

// This file and those with choose, add, imap and folders in their names are
// the program's end of the dialog.

// program is one run of sifruno-mailcopy.
type program struct {
	ctx    context.Context // ends with the broker's words
	folder *os.File
	broker <-chan told
	out    io.Writer
	sleep  func(context.Context, time.Duration) error
}

// Run reads what to do from in, does it with the files in folder, and
// answers on out. It ends as soon as in does; when it returns an error the
// broker knows of nothing that it does not.
func Run(folder *os.File, in io.Reader, out io.Writer) error {
	return run(folder, in, out, sleep)
}

func run(folder *os.File, in io.Reader, out io.Writer, sleep func(context.Context, time.Duration) error) error {
	words := bufio.NewReaderSize(in, maxLine)
	line, err := words.ReadSlice('\n')
	if err != nil {
		return ErrDialog
	}
	var s start
	if decode(line[:len(line)-1], &s) != nil || !s.valid() {
		return ErrDialog
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	broker := make(chan told)
	go func() {
		defer cancel()
		for {
			line, err := words.ReadSlice('\n')
			var t told
			if err != nil || decode(line[:len(line)-1], &t) != nil {
				return
			}
			select {
			case broker <- t:
			case <-ctx.Done():
				return
			}
		}
	}()
	p := &program{ctx: ctx, folder: folder, broker: broker, out: out, sleep: sleep}
	if s.Do == "choose" {
		err = p.choose(s)
	} else {
		err = p.add(s)
	}
	var stop *Stop
	if ctx.Err() == nil && errors.As(err, &stop) {
		return p.say(said{Say: "stopped", Ended: &ended{Reason: stop.Reason, Detail: stop.Detail}})
	}
	return err
}

func (s start) valid() bool {
	switch s.Do {
	case "choose":
		return s.After != nil && s.Server == nil && s.Pending == nil
	case "add":
		return s.After == nil && s.Server != nil && (s.Pending == nil || s.Pending.valid())
	}
	return false
}

// say writes one line to the broker.
func (p *program) say(s said) error {
	line, err := encodeLine(s)
	if err != nil {
		return err
	}
	if p.ctx.Err() != nil {
		return errGone
	}
	_, err = p.out.Write(line)
	return err
}

// hear waits for the broker's answer.
func (p *program) hear() (told, error) {
	select {
	case t := <-p.broker:
		return t, nil
	case <-p.ctx.Done():
		return told{}, errGone
	}
}

var errGone = errors.New("the account service ended the copy")

func (p *program) list(size int64, each func(listing) error) error {
	f, err := openIn(p.folder, ListFile)
	if err != nil {
		return &Stop{Reason: ListUnreadable}
	}
	defer f.Close()
	return readList(f, size, func(l listing) error {
		if p.ctx.Err() != nil {
			return errGone
		}
		return each(l)
	})
}

func (p *program) kept(size int64) (map[Entry]bool, error) {
	if size == 0 {
		return map[Entry]bool{}, nil
	}
	f, err := openIn(p.folder, KeptFile)
	if err != nil {
		return nil, errKept
	}
	defer f.Close()
	return readKept(f, size)
}

// round reads the names of the round, in the order Choose wrote them.
func (p *program) round() (messages []*item, err error) {
	unreadable := &Stop{Reason: RoundUnreadable}
	f, err := openIn(p.folder, RoundFile)
	if err != nil {
		return nil, unreadable
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, MaxPathBytes+1)
	for range MaxRoundMessages + MaxKeywordFiles + 1 {
		name, err := r.ReadSlice(0)
		if errors.Is(err, io.EOF) && len(name) == 0 {
			return messages, nil
		}
		if err != nil {
			return nil, unreadable
		}
		path := string(name[:len(name)-1])
		message, ok := roundName(path)
		if !ok {
			return nil, unreadable
		}
		if message {
			_, folder, file := parsePath(path)
			messages = append(messages, &item{path: path, folder: folder, file: file})
		}
	}
	return nil, unreadable
}

// fetched opens one of rsync's files.
func (p *program) fetched(path string) (*os.File, error) {
	f, err := openIn(p.folder, FilesFolder+"/"+path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, missing
	}
	if err != nil {
		return nil, refusal(Unreadable)
	}
	return f, nil
}

func (p *program) keywords(folder string) []string {
	f, err := p.fetched(strings.TrimPrefix(folder+"/"+keywordFile, "/"))
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxKeywordBytes))
	if err != nil {
		return nil
	}
	return parseKeywords(b)
}
