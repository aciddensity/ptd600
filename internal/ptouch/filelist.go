package ptouch

import (
	"encoding/hex"
	"fmt"

	"brother-d600-updater/internal/pd3"
)

const (
	ExtendedFileRecordLength = 128
	MaxFileRecords           = 1024
)

type FileList struct {
	Command      string       `json:"command_hex"`
	RecordLength int          `json:"record_length"`
	Count        int          `json:"count"`
	Records      []FileRecord `json:"records"`
}

type FileRecord struct {
	Index           int         `json:"index"`
	RawHex          string      `json:"raw_hex"`
	Descriptor      *pd3.Header `json:"descriptor,omitempty"`
	DescriptorError string      `json:"descriptor_error,omitempty"`
}

func ParseExtendedFileList(count int, data []byte) (FileList, error) {
	if count < 0 || count > MaxFileRecords {
		return FileList{}, fmt.Errorf("record count %d is outside the permitted range [0, %d]", count, MaxFileRecords)
	}
	expected := count * ExtendedFileRecordLength
	if len(data) != expected {
		return FileList{}, fmt.Errorf("file-list response is %d bytes; want %d for %d records", len(data), expected, count)
	}

	list := FileList{
		Command:      "1b69466c00",
		RecordLength: ExtendedFileRecordLength,
		Count:        count,
		Records:      make([]FileRecord, 0, count),
	}
	for index := 0; index < count; index++ {
		start := index * ExtendedFileRecordLength
		recordData := data[start : start+ExtendedFileRecordLength]
		record := FileRecord{
			Index:  index,
			RawHex: hex.EncodeToString(recordData),
		}
		descriptor, err := pd3.ParseHeader(recordData)
		if err != nil {
			record.DescriptorError = err.Error()
		} else {
			record.Descriptor = &descriptor
		}
		list.Records = append(list.Records, record)
	}
	return list, nil
}
