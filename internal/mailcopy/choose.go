package mailcopy

import (
	"container/heap"
	"crypto/sha256"
	"encoding/hex"

	"slices"
	"time"
)

// choose picks the next round from the listing. It reads the listing three
// times and keeps of it only a hash for each message: once to count the
// names, once to pick, and once for the keyword files of what it picked.
func (p *program) choose(s start) error {
	kept, err := p.kept(s.KeptBytes)
	if err != nil {
		return err
	}
	here := make(map[half]int, len(kept))
	for e := range kept {
		here[e.name()]++
	}
	clear(kept)
	apart := map[string]bool{}
	for _, id := range s.Earlier {
		apart[id] = true
	}
	listed := make(map[half]int)
	total := 0
	err = p.messages(s.ListBytes, func(l listing, what where, folder, file string) error {
		if total++; total > MaxMessages {
			return &Stop{Reason: ListTooLong}
		}
		if len(apart) > 0 {
			delete(apart, l.id(what, folder, file))
		}
		if what == isMessage {
			listed[nameHash(folder, file)]++
		}
		return nil
	})
	if err != nil {
		return err
	}

	c := Chosen{Total: total, Unfit: map[string]int{}}
	for id := range apart {
		var name half
		if raw, _ := hex.DecodeString(id); copy(name[:], raw) == len(name) && here[name] > 0 {
			delete(apart, id)
		}
	}
	c.Apart = sortedKeys(apart)
	var round oldest
	notes := 0
	err = p.messages(s.ListBytes, func(l listing, what where, folder, file string) error {
		// A name that is there more often than it was copied (the old server
		// moved a message from new to cur while it was listed, or something
		// is wrong with it) is fetched again. Its bytes then say whether it
		// is here. Before anything else: what one source has in no form to
		// copy can be here from another.
		name := nameHash(folder, file)
		if what == isMessage && here[name] >= listed[name] {
			c.Here++
			return nil
		}
		reason := ""
		switch {
		case what == isOdd:
			reason = OddPlace
		case len(l.path) > MaxPathBytes:
			reason = NameTooLong
		case l.kind == listedMissing:
			reason = NotInFile
		case l.size > MaxMessageBytes:
			reason = TooLarge
		case l.size == 0:
			reason = Empty
		}
		if reason != "" {
			c.Unfit[reason]++
			// Named once in each listing, in its first round.
			if notes++; *s.After == (Place{}) && notes <= maxNoted {
				return p.say(said{Say: "not_copied", NotCopied: unfit(l, what, folder, file, reason)})
			}
			return nil
		}
		if !s.After.before(l.place()) {
			c.Before++
			return nil
		}
		c.Left++
		if len(round) == MaxRoundMessages {
			if !l.place().before(round[0].place()) {
				return nil
			}
			heap.Pop(&round)
		}
		heap.Push(&round, l)
		return nil
	})
	if err != nil {
		return err
	}
	slices.SortFunc(round, func(a, b listing) int {
		if a.place().before(b.place()) {
			return -1
		}
		return 1
	})
	needKeywords := map[string]bool{}
	for _, l := range round {
		if c.Messages > 0 && c.Bytes+l.size > MaxRoundBytes {
			break
		}
		c.Messages++
		c.Bytes += l.size
		c.Left--
		c.Next = l.place()
		if err := p.say(said{Say: "name", Name: []byte(l.path)}); err != nil {
			return err
		}
		if _, folder, file := parsePath(l.path); hasKeywords(file) {
			needKeywords[folder] = true
		}
	}
	if len(needKeywords) > 0 {
		names := 0
		err = p.list(s.ListBytes, func(l listing) error {
			what, folder, _ := parsePath(l.path)
			if l.kind != '-' || what != isKeywords || !needKeywords[folder] || l.size > maxKeywordBytes || len(l.path) > MaxPathBytes || names == MaxKeywordFiles {
				return nil
			}
			names++
			delete(needKeywords, folder)
			return p.say(said{Say: "name", Name: []byte(l.path)})
		})
		if err != nil {
			return err
		}
	}
	return p.say(said{Say: "chosen", Chosen: &c})
}

// messages reads the listing for its messages, and those in odd places.
func (p *program) messages(size int64, each func(l listing, what where, folder, file string) error) error {
	return p.list(size, func(l listing) error {
		if !l.file() {
			return nil
		}
		what, folder, file := parsePath(l.path)
		if what != isMessage && what != isOdd {
			return nil
		}
		return each(l, what, folder, file)
	})
}

// id tells a message from the others of its mailbox, also in the listing of
// another source. The one of a message that is here is the name in its entry.
func (l listing) id(what where, folder, file string) string {
	name := nameHash(folder, file)
	if what == isMessage && len(l.path) > MaxPathBytes {
		sum := sha256.Sum256([]byte(l.path))
		copy(name[:], sum[:])
	}
	return hex.EncodeToString(name[:])
}

func unfit(l listing, what where, folder, file, reason string) *NotCopied {
	n := &NotCopied{ID: l.id(what, folder, file), Folder: oldName(folder), Size: l.size, Reason: reason}
	if date, ok := received(l.time, file, time.Now()); ok {
		n.Date = date.Unix()
	}
	return n
}

// oldest is a heap of the round's messages with the newest on top, which is
// the one to give way to an older one.
type oldest []listing

func (o oldest) Len() int           { return len(o) }
func (o oldest) Less(i, j int) bool { return o[j].place().before(o[i].place()) }
func (o oldest) Swap(i, j int)      { o[i], o[j] = o[j], o[i] }
func (o *oldest) Push(x any)        { *o = append(*o, x.(listing)) }
func (o *oldest) Pop() any {
	old := *o
	last := old[len(old)-1]
	*o = old[:len(old)-1]
	return last
}
