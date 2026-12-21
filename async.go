package s7

import (
	"context"
	"time"
)

// Op names an asynchronous job's operation with native Snap7's operation code, as its
// completion callback receives it (Cli_SetAsCallback).
type Op int

// Snap7's operation codes (s7opReadArea and the others in s7_micro_client.h).
const (
	OpReadArea         Op = 1
	OpWriteArea        Op = 2
	OpDBGet            Op = 5
	OpUpload           Op = 6
	OpDownload         Op = 7
	OpListBlocksOfType Op = 11
	OpReadSZLList      Op = 12
	OpReadSZL          Op = 13
	OpCopyRAMToROM     Op = 22
	OpCompress         Op = 23
	OpDBFill           Op = 28
)

// AsyncJob is an operation running on a goroutine of its own: native Snap7's asynchronous
// calls (Cli_AsDBRead and the others). Wait for it, or select on Done.
type AsyncJob[T any] struct {
	op    Op
	done  chan struct{}
	value T
	err   error
}

// Op is the job's operation.
func (j *AsyncJob[T]) Op() Op { return j.op }

// Done is closed when the job has completed.
func (j *AsyncJob[T]) Done() <-chan struct{} { return j.done }

// Completed reports whether the job has completed, without waiting (Cli_CheckAsCompletion).
func (j *AsyncJob[T]) Completed() bool {
	select {
	case <-j.done:
		return true
	default:
		return false
	}
}

// Wait waits for the job and returns its result (Cli_WaitAsCompletion). When ctx ends
// first it returns ctx's error; the job keeps running and can be waited for again.
func (j *AsyncJob[T]) Wait(ctx context.Context) (T, error) {
	select {
	case <-j.done:
		return j.value, j.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

// SetAsCallback sets the function called when an asynchronous job completes, on the job's
// goroutine, with its operation and error (Cli_SetAsCallback); nil clears it.
func (c *Client) SetAsCallback(callback func(op Op, err error)) {
	c.asMu.Lock()
	c.onDone = callback
	c.asMu.Unlock()
}

func startJob[T any](c *Client, op Op, run func() (T, error)) *AsyncJob[T] {
	j := &AsyncJob[T]{op: op, done: make(chan struct{})}
	go func() {
		began := time.Now()
		j.value, j.err = run()
		c.timed(began)
		close(j.done)
		c.asMu.Lock()
		callback := c.onDone
		c.asMu.Unlock()
		if callback != nil {
			callback(op, j.err)
		}
	}()
	return j
}

func none(err error) (struct{}, error) { return struct{}{}, err }

// Unlike Snap7, which runs one job per client at a time, several jobs may run at once:
// the client sends their requests one at a time, as it does for goroutines of your own.

// AsReadArea starts ReadArea.
func (c *Client) AsReadArea(area Area, db, start, size int) *AsyncJob[[]byte] {
	return startJob(c, OpReadArea, func() ([]byte, error) { return c.ReadArea(area, db, start, size) })
}

// AsWriteArea starts WriteArea.
func (c *Client) AsWriteArea(area Area, db, start int, data []byte) *AsyncJob[struct{}] {
	return startJob(c, OpWriteArea, func() (struct{}, error) { return none(c.WriteArea(area, db, start, data)) })
}

// AsRead starts Read.
func (c *Client) AsRead(item Item) *AsyncJob[[]byte] {
	return startJob(c, OpReadArea, func() ([]byte, error) { return c.Read(item) })
}

// AsWrite starts Write.
func (c *Client) AsWrite(item Item, data []byte) *AsyncJob[struct{}] {
	return startJob(c, OpWriteArea, func() (struct{}, error) { return none(c.Write(item, data)) })
}

// AsDBRead starts DBRead.
func (c *Client) AsDBRead(db, start, size int) *AsyncJob[[]byte] {
	return c.AsReadArea(AreaDB, db, start, size)
}

// AsDBWrite starts DBWrite.
func (c *Client) AsDBWrite(db, start int, data []byte) *AsyncJob[struct{}] {
	return c.AsWriteArea(AreaDB, db, start, data)
}

// AsEBRead starts EBRead.
func (c *Client) AsEBRead(start, size int) *AsyncJob[[]byte] {
	return c.AsReadArea(AreaPE, 0, start, size)
}

// AsEBWrite starts EBWrite.
func (c *Client) AsEBWrite(start int, data []byte) *AsyncJob[struct{}] {
	return c.AsWriteArea(AreaPE, 0, start, data)
}

// AsABRead starts ABRead.
func (c *Client) AsABRead(start, size int) *AsyncJob[[]byte] {
	return c.AsReadArea(AreaPA, 0, start, size)
}

// AsABWrite starts ABWrite.
func (c *Client) AsABWrite(start int, data []byte) *AsyncJob[struct{}] {
	return c.AsWriteArea(AreaPA, 0, start, data)
}

// AsMBRead starts MBRead.
func (c *Client) AsMBRead(start, size int) *AsyncJob[[]byte] {
	return c.AsReadArea(AreaMK, 0, start, size)
}

// AsMBWrite starts MBWrite.
func (c *Client) AsMBWrite(start int, data []byte) *AsyncJob[struct{}] {
	return c.AsWriteArea(AreaMK, 0, start, data)
}

// AsTMRead starts TMRead.
func (c *Client) AsTMRead(start, size int) *AsyncJob[[]byte] {
	return c.AsReadArea(AreaTM, 0, start, size)
}

// AsTMWrite starts TMWrite.
func (c *Client) AsTMWrite(start int, data []byte) *AsyncJob[struct{}] {
	return c.AsWriteArea(AreaTM, 0, start, data)
}

// AsCTRead starts CTRead.
func (c *Client) AsCTRead(start, size int) *AsyncJob[[]byte] {
	return c.AsReadArea(AreaCT, 0, start, size)
}

// AsCTWrite starts CTWrite.
func (c *Client) AsCTWrite(start int, data []byte) *AsyncJob[struct{}] {
	return c.AsWriteArea(AreaCT, 0, start, data)
}

// AsDBGet starts DBGet.
func (c *Client) AsDBGet(db, size int) *AsyncJob[[]byte] {
	return startJob(c, OpDBGet, func() ([]byte, error) { return c.DBGet(db, size) })
}

// AsDBFill starts DBFill.
func (c *Client) AsDBFill(db int, filler byte, size int) *AsyncJob[struct{}] {
	return startJob(c, OpDBFill, func() (struct{}, error) { return none(c.DBFill(db, filler, size)) })
}

// AsReadSZL starts ReadSZL.
func (c *Client) AsReadSZL(id, index uint16) *AsyncJob[SZL] {
	return startJob(c, OpReadSZL, func() (SZL, error) { return c.ReadSZL(id, index) })
}

// AsReadSZLList starts ReadSZLList.
func (c *Client) AsReadSZLList() *AsyncJob[[]uint16] {
	return startJob(c, OpReadSZLList, c.ReadSZLList)
}

// AsListBlocksOfType starts ListBlocksOfType.
func (c *Client) AsListBlocksOfType(t BlockType) *AsyncJob[[]BlockEntry] {
	return startJob(c, OpListBlocksOfType, func() ([]BlockEntry, error) { return c.ListBlocksOfType(t) })
}

// AsFullUpload starts FullUpload.
func (c *Client) AsFullUpload(t BlockType, number int) *AsyncJob[[]byte] {
	return startJob(c, OpUpload, func() ([]byte, error) { return c.FullUpload(t, number) })
}

// AsUpload starts Upload.
func (c *Client) AsUpload(number int) *AsyncJob[[]byte] {
	return startJob(c, OpUpload, func() ([]byte, error) { return c.Upload(number) })
}

// AsDownload starts Download.
func (c *Client) AsDownload(data []byte, number int) *AsyncJob[struct{}] {
	return startJob(c, OpDownload, func() (struct{}, error) { return none(c.Download(data, number)) })
}

// AsCopyRAMToROM starts CopyRAMToROM.
func (c *Client) AsCopyRAMToROM() *AsyncJob[struct{}] {
	return startJob(c, OpCopyRAMToROM, func() (struct{}, error) { return none(c.CopyRAMToROM()) })
}

// AsCompress starts Compress.
func (c *Client) AsCompress() *AsyncJob[struct{}] {
	return startJob(c, OpCompress, func() (struct{}, error) { return none(c.Compress()) })
}
