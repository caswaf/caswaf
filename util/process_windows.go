// Copyright 2026 The casbin Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build windows

package util

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type processInfo struct {
	parentPid int
	exeName   string
}

func getProcessInfos() (map[int]processInfo, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)

	res := map[int]processInfo{}
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	err = windows.Process32First(snapshot, &entry)
	for err == nil {
		res[int(entry.ProcessID)] = processInfo{
			parentPid: int(entry.ParentProcessID),
			exeName:   strings.ToLower(windows.UTF16ToString(entry.ExeFile[:])),
		}
		err = windows.Process32Next(snapshot, &entry)
	}
	return res, nil
}

func getSupervisorPid(pid int) int {
	infos, err := getProcessInfos()
	if err != nil {
		return 0
	}

	info, ok := infos[pid]
	if !ok {
		return 0
	}
	parent, ok := infos[info.parentPid]
	if !ok || parent.exeName != info.exeName {
		return 0
	}
	return info.parentPid
}
