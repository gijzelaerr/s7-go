package s7

import (
	"slices"
)

// The multi-variable read optimizer of python-snap7 (snap7/optimizer.py), following s7-lean's
// Optimizer model: items are sorted, merged into contiguous blocks when they share a
// byte-addressed area and lie close together, oversized blocks are split at item boundaries,
// and blocks are packed greedily into requests that fit the negotiated PDU.

// ReadItem is one byte range to read, as the optimizer plans it. Index is the item's
// position in the caller's list.
type ReadItem struct {
	Area   Area
	DB     int
	Offset int
	Bit    int
	Length int
	Index  int
}

func (i ReadItem) end() int { return i.Offset + i.Length }

// ReadBlock is one contiguous range a request reads, and the items it serves.
type ReadBlock struct {
	Area   Area
	DB     int
	Start  int
	Length int
	Items  []ReadItem
}

func (b ReadBlock) end() int { return b.Start + b.Length }

func mergeable(a Area) bool { return a == AreaPE || a == AreaPA || a == AreaMK || a == AreaDB }

func sortItems(items []ReadItem) []ReadItem {
	out := slices.Clone(items)
	slices.SortStableFunc(out, func(a, b ReadItem) int {
		switch {
		case a.Area != b.Area:
			return int(a.Area) - int(b.Area)
		case a.DB != b.DB:
			return cmp(a.DB, b.DB)
		case a.Offset != b.Offset:
			return cmp(a.Offset, b.Offset)
		case a.Bit != b.Bit:
			return cmp(a.Bit, b.Bit)
		}
		return cmp(b.Length, a.Length)
	})
	return out
}

func cmp(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func blockOf(i ReadItem) ReadBlock {
	return ReadBlock{Area: i.Area, DB: i.DB, Start: i.Offset, Length: i.Length, Items: []ReadItem{i}}
}

func mergeItems(maxGap, maxBlock int, sorted []ReadItem) []ReadBlock {
	var out []ReadBlock
	for n, i := range sorted {
		if n > 0 {
			b := &out[len(out)-1]
			if i.Area == b.Area && i.DB == b.DB && mergeable(b.Area) && i.Offset <= b.end()+maxGap &&
				max(b.end(), i.end())-b.Start <= maxBlock {
				b.Length = max(b.end(), i.end()) - b.Start
				b.Items = append(b.Items, i)
				continue
			}
		}
		out = append(out, blockOf(i))
	}
	return out
}

func splitBlock(maxBlock int, b ReadBlock) []ReadBlock {
	if b.Length <= maxBlock {
		return []ReadBlock{b}
	}
	if len(b.Items) == 0 {
		return nil
	}
	var out []ReadBlock
	start, stop := b.Items[0].Offset, b.Items[0].Offset
	var current []ReadItem
	for _, i := range b.Items {
		newStop := max(stop, i.end())
		if len(current) > 0 && newStop-start > maxBlock {
			out = append(out, ReadBlock{Area: b.Area, DB: b.DB, Start: start, Length: stop - start, Items: current})
			start, stop, current = i.Offset, i.end(), []ReadItem{i}
			continue
		}
		stop = newStop
		current = append(current, i)
	}
	return append(out, ReadBlock{Area: b.Area, DB: b.DB, Start: start, Length: stop - start, Items: current})
}

func packetize(pdu, maxItems int, blocks []ReadBlock) [][]ReadBlock {
	var split []ReadBlock
	for _, b := range blocks {
		split = append(split, splitBlock(max(pdu-18, 0), b)...)
	}
	var out [][]ReadBlock
	var current []ReadBlock
	request, reply := 14, 14
	for _, b := range split {
		cost := 4 + b.Length + b.Length%2
		fits := request+12 <= pdu && reply+cost <= pdu && len(current) < maxItems
		if len(current) > 0 && !fits {
			out = append(out, current)
			current, request, reply = nil, 14, 14
		}
		current = append(current, b)
		request += 12
		reply += cost
	}
	if len(current) > 0 {
		out = append(out, current)
	}
	return out
}

// PlanReads groups items into requests as python-snap7's read optimizer does: items at most
// maxGap bytes apart merge into blocks of at most maxBlock bytes, and each request holds at
// most maxItems blocks and fits a PDU of pdu bytes, request and reply.
func PlanReads(maxGap, maxBlock, pdu, maxItems int, items []ReadItem) [][]ReadBlock {
	return packetize(pdu, maxItems, mergeItems(maxGap, maxBlock, sortItems(items)))
}
