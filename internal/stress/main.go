// Command stress is the client integration/stress.py runs: HOST PORT SECONDS SEED. It
// writes and reads back data, reads several items at once and asks for CPU information
// until SECONDS have passed, connects again when the connection is gone, and prints what
// happened as one line of JSON.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"time"

	s7 "github.com/gijzelaerr/s7-go"
)

const (
	db      = 2
	dbSize  = 65536
	longest = 1200
)

type result struct {
	OK         int      `json:"ok"`
	Errors     int      `json:"errors"`
	Connects   int      `json:"connects"`
	Mismatches int      `json:"mismatches"`
	WrongSize  int      `json:"wrong_size"`
	Unexpected []string `json:"unexpected"`
	SlowestMS  int64    `json:"slowest_ms"`
	Recovered  bool     `json:"recovered"`
}

type stress struct {
	result
	rng     *rand.Rand
	start   int
	written []byte // what the last successful write left at start
}

func (s *stress) compare(got, want []byte) {
	if len(got) != len(want) {
		s.WrongSize++
	} else if !bytes.Equal(got, want) {
		s.Mismatches++
	}
}

func (s *stress) writeAndRead(c *s7.Client) error {
	s.written = nil
	data := make([]byte, 1+s.rng.Intn(longest))
	s.rng.Read(data)
	s.start = s.rng.Intn(dbSize - len(data))
	if err := c.DBWrite(db, s.start, data); err != nil {
		return err
	}
	s.written = data
	got, err := c.DBRead(db, s.start, len(data))
	if err == nil {
		s.compare(got, data)
	}
	return err
}

func (s *stress) readItems(c *s7.Client) error {
	if len(s.written) < 8 {
		return s.writeAndRead(c)
	}
	items := make([]s7.Item, 5)
	for i := range items {
		size := 1 + s.rng.Intn(min(200, len(s.written)))
		items[i] = s7.Item{Area: s7.AreaDB, DB: db, Start: s.start + s.rng.Intn(len(s.written)-size+1), Count: size}
	}
	got, err := c.ReadMulti(items)
	if err != nil {
		return err
	}
	if len(got) != len(items) {
		s.WrongSize++
		return nil
	}
	for i, r := range got {
		if err := r.Err(); err != nil {
			return err
		}
		at := items[i].Start - s.start
		s.compare(r.Data, s.written[at:at+items[i].Count])
	}
	return nil
}

func (s *stress) information(c *s7.Client) (err error) {
	switch s.rng.Intn(8) {
	case 0:
		_, err = c.CPUInfo()
	case 1:
		_, err = c.CPUState()
	case 2:
		_, err = c.ListBlocks()
	case 3:
		_, err = c.ListBlocksOfType(s7.BlockDB)
	case 4:
		_, err = c.BlockInfo(s7.BlockDB, 1)
	case 5:
		_, err = c.Clock()
	case 6:
		_, err = c.FullUpload(s7.BlockDB, 1)
	default:
		_, err = c.ReadSZL(0x001C, 0)
	}
	return err
}

func own(err error) bool {
	return errors.Is(err, s7.ErrConnection) || errors.Is(err, s7.ErrProtocol) || errors.Is(err, s7.ErrTimeout) || errors.Is(err, s7.ErrPLC)
}

func main() {
	if len(os.Args) != 5 {
		fmt.Fprintln(os.Stderr, "usage: stress HOST PORT SECONDS SEED")
		os.Exit(2)
	}
	port, _ := strconv.Atoi(os.Args[2])
	seconds, _ := strconv.ParseFloat(os.Args[3], 64)
	seed, _ := strconv.ParseInt(os.Args[4], 10, 64)
	end := time.Now().Add(time.Duration(seconds * float64(time.Second)))
	s := &stress{rng: rand.New(rand.NewSource(seed))}
	s.Unexpected = []string{}
	var c *s7.Client
	for time.Now().Before(end) {
		began := time.Now()
		var err error
		if c == nil || !c.Connected() {
			s.Connects++
			c, err = s7.Connect(context.Background(), os.Args[1], 0, 1, &s7.Options{Port: port, Timeout: 500 * time.Millisecond})
		} else {
			switch choice := s.rng.Intn(500); {
			case choice == 0:
				err = c.Close()
			case choice < 250:
				err = s.writeAndRead(c)
			case choice < 400:
				err = s.readItems(c)
			default:
				err = s.information(c)
			}
		}
		s.SlowestMS = max(s.SlowestMS, time.Since(began).Milliseconds())
		s.Recovered = err == nil
		if err == nil {
			s.OK++
			continue
		}
		s.Errors++
		if !own(err) {
			s.Unexpected = append(s.Unexpected, fmt.Sprintf("%T: %v", err, err))
		}
		fmt.Fprintln(os.Stderr, err)
		time.Sleep(10 * time.Millisecond)
	}
	if c != nil {
		_ = c.Close()
	}
	_ = json.NewEncoder(os.Stdout).Encode(s.result)
}
