// Copyright 2023 The casbin Authors. All Rights Reserved.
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

package util

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func getPidByPort(port int) (int, error) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("cmd", "/c", "netstat -ano | findstr :"+strconv.Itoa(port))
	case "darwin", "linux":
		cmd = exec.Command("lsof", "-t", "-sTCP:LISTEN", "-i", "TCP:"+strconv.Itoa(port))
	default:
		return 0, fmt.Errorf("unsupported OS: %s", runtime.GOOS)
	}

	output, err := cmd.Output()
	if err != nil {
		if runtime.GOOS == "linux" && errors.Is(err, exec.ErrNotFound) {
			return getPidByPortFromProc(port)
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			if exitErr.ExitCode() == 1 {
				return 0, nil
			}
		}
		return 0, err
	}

	lines := strings.Split(string(output), "\n")
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) > 0 {
			if runtime.GOOS == "windows" {
				if len(fields) >= 2 && fields[1] == "0.0.0.0:"+strconv.Itoa(port) {
					pid, err := strconv.Atoi(fields[len(fields)-1])
					if err != nil {
						return 0, err
					}

					return pid, nil
				}
			} else {
				pid, err := strconv.Atoi(fields[0])
				if err != nil {
					return 0, err
				}

				return pid, nil
			}
		}
	}

	return 0, nil
}

func getListenInodesFromProc(port int) map[string]bool {
	inodes := map[string]bool{}
	hexPort := fmt.Sprintf(":%04X", port)
	for _, file := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}

		lines := strings.Split(string(data), "\n")
		for _, line := range lines[1:] {
			fields := strings.Fields(line)
			if len(fields) < 10 {
				continue
			}
			if fields[3] == "0A" && strings.HasSuffix(fields[1], hexPort) && fields[9] != "0" {
				inodes[fields[9]] = true
			}
		}
	}
	return inodes
}

func getPidByPortFromProc(port int) (int, error) {
	inodes := getListenInodesFromProc(port)
	if len(inodes) == 0 {
		return 0, nil
	}

	fdDirs, err := filepath.Glob("/proc/[0-9]*/fd")
	if err != nil {
		return 0, err
	}

	for _, fdDir := range fdDirs {
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(fdDir)))
		if err != nil || pid == os.Getpid() {
			continue
		}

		entries, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}

		for _, entry := range entries {
			link, err := os.Readlink(filepath.Join(fdDir, entry.Name()))
			if err != nil || !strings.HasPrefix(link, "socket:[") {
				continue
			}
			if inodes[strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")] {
				return pid, nil
			}
		}
	}

	return 0, nil
}

func StopOldInstance(port int) error {
	pid, err := getPidByPort(port)
	if err != nil {
		return err
	}
	if pid == 0 {
		return nil
	}

	// the supervisor of the old instance would start it again right away, then the two instances stop each other
	supervisorPid := getSupervisorPid(pid)
	if supervisorPid != 0 && supervisorPid != os.Getpid() && supervisorPid != os.Getppid() {
		supervisor, err := os.FindProcess(supervisorPid)
		if err == nil {
			err = supervisor.Kill()
			if err == nil {
				fmt.Printf("The supervisor of the old instance with pid: %d has been stopped\n", supervisorPid)
			}
		}
	}

	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}

	err = process.Kill()
	if err != nil {
		return err
	}

	fmt.Printf("The old instance with pid: %d has been stopped\n", pid)
	return nil
}
