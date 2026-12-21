package s7

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// BlockType is the code of a block type.
type BlockType byte

// The block types.
const (
	BlockOB  BlockType = 0x38
	BlockDB  BlockType = 0x41
	BlockSDB BlockType = 0x42
	BlockFC  BlockType = 0x43
	BlockSFC BlockType = 0x44
	BlockFB  BlockType = 0x45
	BlockSFB BlockType = 0x46
)

// Valid reports whether t is one of the seven block types.
func (t BlockType) Valid() bool { return t == BlockOB || (t >= BlockDB && t <= BlockSFB) }

func (t BlockType) String() string {
	switch t {
	case BlockOB:
		return "OB"
	case BlockDB:
		return "DB"
	case BlockSDB:
		return "SDB"
	case BlockFC:
		return "FC"
	case BlockSFC:
		return "SFC"
	case BlockFB:
		return "FB"
	case BlockSFB:
		return "SFB"
	}
	return fmt.Sprintf("BlockType(0x%02X)", byte(t))
}

func checkBlockType(t BlockType) error {
	if !t.Valid() {
		return invalidArgument("unknown block type 0x%02X", byte(t))
	}
	return nil
}

func decimal(value, digits int) ([]byte, error) {
	limit := 1
	for i := 0; i < digits; i++ {
		limit *= 10
	}
	if value < 0 || value >= limit {
		return nil, invalidArgument("%d does not fit %d decimal digits", value, digits)
	}
	return []byte(fmt.Sprintf("%0*d", digits, value)), nil
}

// EncodeListBlocks is the USER_DATA request for the block counts.
func EncodeListBlocks(reference uint16) ([]byte, error) {
	return encodeUserData(reference, userDataParameters(GroupBlockInfo, SubListAll, 0, false), emptyUserData)
}

// EncodeListBlocksOfType is the USER_DATA request for the blocks of one type.
func EncodeListBlocksOfType(reference uint16, t BlockType) ([]byte, error) {
	if err := checkBlockType(t); err != nil {
		return nil, err
	}
	return encodeUserData(reference, userDataParameters(GroupBlockInfo, SubListBlocksOfType, 0, false),
		[]byte{0xFF, transportOctet, 0, 2, 0x30, byte(t)})
}

// EncodeBlockInfo is the USER_DATA request for one block's information.
func EncodeBlockInfo(reference uint16, t BlockType, number int) ([]byte, error) {
	if err := checkBlockType(t); err != nil {
		return nil, err
	}
	digits, err := decimal(number, 5)
	if err != nil {
		return nil, err
	}
	return encodeUserData(reference, userDataParameters(GroupBlockInfo, SubBlockInfo, 0, false),
		concat([]byte{0xFF, transportOctet, 0, 8, 0x30, byte(t)}, digits, []byte{'A'}))
}

// BlockCounts are the numbers of blocks of each type.
type BlockCounts struct {
	OB, FB, FC, SFB, SFC, DB, SDB int
}

// DecodeBlockCounts decodes the payload of a list-blocks answer: seven 4-byte records,
// one per block type, none repeated.
func DecodeBlockCounts(payload []byte) (BlockCounts, error) {
	var bc BlockCounts
	if len(payload) != 28 {
		return bc, decodeError(0, "block-count response must contain 28 bytes")
	}
	seen := map[byte]bool{}
	for i := 0; i < 28; i += 4 {
		if payload[i] != 0x30 {
			return bc, decodeError(i, "invalid block-count prefix")
		}
		t := BlockType(payload[i+1])
		if !t.Valid() {
			return bc, decodeError(i+1, "unknown block type")
		}
		if seen[byte(t)] {
			return bc, decodeError(i+1, "duplicate block-count type")
		}
		seen[byte(t)] = true
		n := int(payload[i+2])<<8 | int(payload[i+3])
		switch t {
		case BlockOB:
			bc.OB = n
		case BlockDB:
			bc.DB = n
		case BlockSDB:
			bc.SDB = n
		case BlockFC:
			bc.FC = n
		case BlockSFC:
			bc.SFC = n
		case BlockFB:
			bc.FB = n
		case BlockSFB:
			bc.SFB = n
		}
	}
	return bc, nil
}

// BlockEntry is one block of a list-blocks-of-type answer.
type BlockEntry struct {
	Number   int
	Flags    byte
	Language byte
}

// DecodeBlockEntries decodes the payload of a list-blocks-of-type answer.
func DecodeBlockEntries(payload []byte) ([]BlockEntry, error) {
	if len(payload)%4 != 0 {
		return nil, decodeError(0, "block-list payload is not aligned to four-byte entries")
	}
	out := make([]BlockEntry, 0, len(payload)/4)
	for i := 0; i < len(payload); i += 4 {
		out = append(out, BlockEntry{Number: int(payload[i])<<8 | int(payload[i+1]), Flags: payload[i+2], Language: payload[i+3]})
	}
	return out, nil
}

// BlockInfo is a block's information.
type BlockInfo struct {
	BlockType    byte // the outer byte at payload offset 1
	SubBlockType byte // payload offset 11
	Number       int
	Language     byte
	Flags        byte
	MC7Size      int
	LoadSize     int
	LocalData    int
	SBBLength    int
	Checksum     int
	Version      byte
	CodeDate     []byte // 6 raw bytes
	IntfDate     []byte // 6 raw bytes
	Author       string
	Family       string
	Header       string
}

func fixedASCII(b []byte) string { return strings.TrimRight(string(b), "\x00 ") }

// DecodeBlockInfo decodes the 78-byte payload of a block-info answer.
func DecodeBlockInfo(p []byte) (BlockInfo, error) {
	if len(p) < 78 {
		return BlockInfo{}, decodeError(len(p), "block-info payload must contain 78 bytes")
	}
	if len(p) > 78 {
		return BlockInfo{}, decodeError(78, "block-info payload has trailing bytes")
	}
	w := func(i int) int { return int(p[i])<<8 | int(p[i+1]) }
	return BlockInfo{
		BlockType: p[1], SubBlockType: p[11], Flags: p[9], Language: p[10], Number: w(12),
		LoadSize:  int(p[14])<<24 | int(p[15])<<16 | int(p[16])<<8 | int(p[17]),
		SBBLength: w(34), LocalData: w(38), MC7Size: w(40),
		CodeDate: append([]byte(nil), p[22:28]...), IntfDate: append([]byte(nil), p[28:34]...),
		Author: fixedASCII(p[42:50]), Family: fixedASCII(p[50:58]), Header: fixedASCII(p[58:66]),
		Version: p[66], Checksum: w(68),
	}, nil
}

// Snap7's TS7CompactBlockInfo (36 bytes) and TS7BlockFooter (56 bytes), src/core/s7_types.h.
const (
	compactHeaderSize = 36
	blockFooterSize   = 56
)

// DecodePgBlockInfo reads block information from a whole block as FullUpload returns it,
// without a PLC (Snap7's Cli_GetPgBlockInfo): the 36-byte compact header, whose load size
// must equal the block's length, the MC7 code and the 56-byte footer with the author,
// family and name. BlockType and SubBlockType are both the header's sub-block type (0x0A
// for a DB), as Snap7 reports it; Checksum and Version are 0, as Snap7 leaves them; the
// dates are the header's 6 bytes (milliseconds, days since 1984), as in DecodeBlockInfo.
func DecodePgBlockInfo(block []byte) (BlockInfo, error) {
	if len(block) < compactHeaderSize {
		return BlockInfo{}, decodeError(len(block), "a block has a 36-byte header")
	}
	w := func(i int) int { return int(block[i])<<8 | int(block[i+1]) }
	if load := int(binary.BigEndian.Uint32(block[8:12])); load != len(block) {
		return BlockInfo{}, decodeError(8, fmt.Sprintf("block header gives a load size of %d for %d bytes", load, len(block)))
	}
	mc7 := w(34)
	if compactHeaderSize+mc7+blockFooterSize > len(block) {
		return BlockInfo{}, decodeError(34, fmt.Sprintf("MC7 code of %d bytes leaves no room for the footer", mc7))
	}
	footer := block[len(block)-blockFooterSize:]
	return BlockInfo{
		BlockType: block[5], SubBlockType: block[5], Flags: block[3], Language: block[4], Number: w(6),
		LoadSize: len(block), CodeDate: append([]byte(nil), block[16:22]...), IntfDate: append([]byte(nil), block[22:28]...),
		SBBLength: w(28), LocalData: w(32), MC7Size: mc7,
		Author: fixedASCII(footer[20:28]), Family: fixedASCII(footer[28:36]), Header: fixedASCII(footer[36:44]),
	}, nil
}

func blockAddress(t BlockType, number int, suffix byte) ([]byte, error) {
	if err := checkBlockType(t); err != nil {
		return nil, err
	}
	digits, err := decimal(number, 5)
	if err != nil {
		return nil, err
	}
	return concat([]byte{'_', '0', byte(t)}, digits, []byte{suffix}), nil
}

// EncodeStartUpload starts the upload of a block.
func EncodeStartUpload(reference uint16, t BlockType, number int) ([]byte, error) {
	addr, err := blockAddress(t, number, 'A')
	if err != nil {
		return nil, err
	}
	return encodeJob(reference, concat([]byte{FunctionStartUpload, 0, 0, 0, 0, 0, 0, 0, 9}, addr), nil)
}

// EncodeUpload asks for the next fragment of an upload.
func EncodeUpload(reference uint16, uploadID byte) ([]byte, error) {
	return encodeJob(reference, []byte{FunctionUpload, 0, 0, 0, 0, 0, 0, uploadID}, nil)
}

// EncodeEndUpload ends an upload.
func EncodeEndUpload(reference uint16, uploadID byte) ([]byte, error) {
	return encodeJob(reference, []byte{FunctionEndUpload, 0, 0, 0, 0, 0, 0, uploadID}, nil)
}

// StartUpload is the answer to a start-upload job.
type StartUpload struct {
	UploadID byte
	// LoadSize is the block length the PLC announces, or -1 when the answer has none.
	LoadSize int
}

// DecodeStartUpload decodes the answer to a start-upload job.
func DecodeStartUpload(reference uint16, r Response) (StartUpload, error) {
	if err := r.validate(reference, FunctionStartUpload, "start upload"); err != nil {
		return StartUpload{}, err
	}
	if len(r.Parameters) != 8 && len(r.Parameters) != 16 {
		return StartUpload{}, decodeError(ackHeaderSize, "start-upload response must contain 8 or 16 parameter bytes")
	}
	if len(r.Data) != 0 {
		return StartUpload{}, decodeError(ackHeaderSize, "start-upload response must not contain data")
	}
	s := StartUpload{UploadID: r.Parameters[7], LoadSize: -1}
	if len(r.Parameters) == 16 {
		n := 0
		for i, b := range r.Parameters[11:16] {
			if b < '0' || b > '9' {
				return StartUpload{}, decodeError(ackHeaderSize+11+i, "expected an ASCII decimal digit")
			}
			n = n*10 + int(b-'0')
		}
		s.LoadSize = n
	}
	return s, nil
}

// UploadFragment is one fragment of an upload.
type UploadFragment struct {
	Last bool
	Data []byte
}

// DecodeUploadFragment decodes the answer to an upload job.
func DecodeUploadFragment(reference uint16, r Response) (UploadFragment, error) {
	if err := r.validate(reference, FunctionUpload, "upload"); err != nil {
		return UploadFragment{}, err
	}
	if len(r.Parameters) != 2 {
		return UploadFragment{}, decodeError(ackHeaderSize, "upload response parameters must contain two bytes")
	}
	flag := r.Parameters[1]
	if flag != 0 && flag != 1 {
		return UploadFragment{}, decodeError(ackHeaderSize+1, "invalid upload continuation flag")
	}
	c := newCursor(r.Data)
	declared, err := c.u16()
	if err != nil {
		return UploadFragment{}, err
	}
	marker, err := c.u16()
	if err != nil {
		return UploadFragment{}, err
	}
	if marker != 0x00FB {
		return UploadFragment{}, decodeError(ackHeaderSize+4, "invalid upload data marker")
	}
	if int(declared)+4 != len(r.Data) {
		return UploadFragment{}, decodeError(ackHeaderSize+2, "upload data length does not match its section")
	}
	return UploadFragment{Last: flag == 0, Data: r.Data[4:]}, nil
}

// DecodeEndUpload checks the answer to an end-upload job.
func DecodeEndUpload(reference uint16, r Response) error {
	if err := r.validate(reference, FunctionEndUpload, "end upload"); err != nil {
		return err
	}
	if len(r.Parameters) != 1 || len(r.Data) != 0 {
		return decodeError(ackHeaderSize, "invalid end-upload response")
	}
	return nil
}

func encodePI(reference uint16, head []byte, service string) ([]byte, error) {
	return encodeJob(reference, concat(head, []byte(service)), nil)
}

// EncodePLCStop stops the CPU.
func EncodePLCStop(reference uint16) ([]byte, error) {
	return encodePI(reference, []byte{FunctionPLCStop, 0, 0, 0, 0, 0, 9}, "P_PROGRAM")
}

// EncodePLCHotStart starts the CPU (warm restart).
func EncodePLCHotStart(reference uint16) ([]byte, error) {
	return encodePI(reference, []byte{FunctionPLCControl, 0, 0, 0, 0, 0, 0, 0xFD, 0, 0, 9}, "P_PROGRAM")
}

// EncodePLCColdStart starts the CPU from cold.
func EncodePLCColdStart(reference uint16) ([]byte, error) {
	return encodePI(reference, []byte{FunctionPLCControl, 0, 0, 0, 0, 0, 0, 0xFD, 0, 2, 'C', ' ', 9}, "P_PROGRAM")
}

// EncodeCompress compresses the PLC memory.
func EncodeCompress(reference uint16) ([]byte, error) {
	return encodePI(reference, []byte{FunctionPLCControl, 0, 0, 0, 0, 0, 0, 0xFD, 0, 0, 5}, "_GARB")
}

// EncodeCopyRAMToROM copies RAM to ROM.
func EncodeCopyRAMToROM(reference uint16) ([]byte, error) {
	return encodePI(reference, []byte{FunctionPLCControl, 0, 0, 0, 0, 0, 0, 0xFD, 0, 2, 'E', 'P', 5}, "_MODU")
}

func encodeBlockPI(reference uint16, t BlockType, number int, mode byte, service string) ([]byte, error) {
	if err := checkBlockType(t); err != nil {
		return nil, err
	}
	digits, err := decimal(number, 5)
	if err != nil {
		return nil, err
	}
	head := concat([]byte{FunctionPLCControl, 0, 0, 0, 0, 0, 0, 0xFD, 0, 10, 1, 0, 0x30, byte(t)}, digits, []byte{mode, 5})
	return encodePI(reference, head, service)
}

// EncodeDeleteBlock deletes a block.
func EncodeDeleteBlock(reference uint16, t BlockType, number int) ([]byte, error) {
	return encodeBlockPI(reference, t, number, 'B', "_DELE")
}

// EncodeInsertBlock inserts (activates) a downloaded block.
func EncodeInsertBlock(reference uint16, t BlockType, number int) ([]byte, error) {
	return encodeBlockPI(reference, t, number, 'P', "_INSE")
}

// DecodePLCControl checks the acknowledgement of a PLC control job (function 0x28 or
// 0x29): one or two parameter bytes and no data, as ACK or ACK_DATA.
func DecodePLCControl(reference uint16, function byte, r Response) error {
	if err := r.validateAcknowledgement(reference, function, "PLC control"); err != nil {
		return err
	}
	if len(r.Parameters) != 1 && len(r.Parameters) != 2 {
		return decodeError(ackHeaderSize, "PLC control response must have one or two parameter bytes")
	}
	if len(r.Data) != 0 {
		return decodeError(ackHeaderSize+len(r.Parameters), "PLC control response must not contain data")
	}
	return nil
}

// EncodeRequestDownload asks the PLC to download a block of loadSize bytes whose MC7
// code is mc7Size bytes.
func EncodeRequestDownload(reference uint16, t BlockType, number, loadSize, mc7Size int) ([]byte, error) {
	addr, err := blockAddress(t, number, 'P')
	if err != nil {
		return nil, err
	}
	load, err := decimal(loadSize, 6)
	if err != nil {
		return nil, err
	}
	mc7, err := decimal(mc7Size, 6)
	if err != nil {
		return nil, err
	}
	return encodeJob(reference, concat([]byte{FunctionRequestDownload, 0, 1, 0, 0, 0, 0, 0, 9}, addr, []byte{0x0D, '1'}, load, mc7), nil)
}

// DecodeRequestDownload checks the acknowledgement of a request-download job.
func DecodeRequestDownload(reference uint16, r Response) error {
	if err := r.validate(reference, FunctionRequestDownload, "request download"); err != nil {
		return err
	}
	if len(r.Parameters) != 1 || len(r.Data) != 0 {
		return decodeError(ackHeaderSize, "invalid request-download acknowledgement")
	}
	return nil
}

// ValidateDownloadServiceRequest checks a job the PLC sends during a download: function
// 0x1B (download block) or 0x1C (download ended) for the block being downloaded.
func ValidateDownloadServiceRequest(job Job, function byte, t BlockType, number int) error {
	addr, err := blockAddress(t, number, 'P')
	if err != nil {
		return decodeError(0, err.Error())
	}
	want := concat([]byte{function, 0, 0, 0, 0, 0, 0, 0, 9}, addr)
	if string(job.Parameters) != string(want) {
		return decodeError(jobHeaderSize, "invalid PLC download service parameters or block address")
	}
	if len(job.Data) != 0 {
		return decodeError(jobHeaderSize+len(job.Parameters), "PLC download service request must not contain data")
	}
	return nil
}

// EncodeDownloadFragment answers the PLC's download-block job with one fragment.
func EncodeDownloadFragment(reference uint16, last bool, payload []byte) ([]byte, error) {
	more := byte(1)
	if last {
		more = 0
	}
	if len(payload)+4 > maxSectionSize {
		return nil, invalidArgument("download fragment too large")
	}
	return encodeAckData(reference, []byte{FunctionDownloadBlock, more}, concat(be16(uint16(len(payload))), []byte{0, 0xFB}, payload))
}

// EncodeDownloadEnded answers the PLC's download-ended job.
func EncodeDownloadEnded(reference uint16) ([]byte, error) {
	return encodeAckData(reference, []byte{FunctionDownloadEnded}, nil)
}
