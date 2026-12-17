//go:build linux

package epd

import (
	"testing"
	"unsafe"
)

func TestMxcfbUpdateDataABISizes(t *testing.T) {
	cases := []struct {
		name  string
		ioctl uintptr
		size  uintptr
		want  uintptr
	}{
		{"MTK", mxcfbSendUpdateMTK, unsafe.Sizeof(mxcfbUpdateDataMTK{}), 96},
		{"Zelda", mxcfbSendUpdateZelda, unsafe.Sizeof(mxcfbUpdateDataZelda{}), 88},
		{"Rex", mxcfbSendUpdateRex, unsafe.Sizeof(mxcfbUpdateDataRex{}), 80},
		{"Wario", mxcfbSendUpdateWario, unsafe.Sizeof(mxcfbUpdateDataWario{}), 72},
		{"V1", mxcfbSendUpdateV1, unsafe.Sizeof(mxcfbUpdateDataV1{}), 68},
	}

	for _, tc := range cases {
		if tc.size != tc.want {
			t.Errorf("%s struct size = %d, want %d", tc.name, tc.size, tc.want)
		}
		wantIoctl := uintptr((1 << 30) | (tc.want << 16) | ('F' << 8) | 0x2e)
		if tc.ioctl != wantIoctl {
			t.Errorf("%s ioctl = 0x%x, want 0x%x", tc.name, tc.ioctl, wantIoctl)
		}
	}
}
