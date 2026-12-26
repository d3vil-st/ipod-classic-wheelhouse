// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import "strings"

// The front ends show a flow as a few stages; its steps, which say more,
// are in the log and under the stage that runs.
const (
	StagePrepare    = "Prepare the firmware"
	StageBootloader = "Install the bootloader patch"
	StageWrite      = "Write the firmware"
	StageCheck      = "Restart and check"

	StageFind      = "Find the iPod"
	StagePartition = "Check the music partition"
)

// Stages are the stages of a flow (a wheelhouse command), in order.
var Stages = map[string][]string{
	"install":   {StagePrepare, StageBootloader, StageWrite, StageCheck},
	"update":    {StagePrepare, StageWrite, StageCheck},
	"restore":   {StagePrepare, StageWrite, StageCheck},
	"partition": {StageFind, StagePartition},
}

// StageOf is the stage a step (UI.Step's title) belongs to.
func StageOf(step string) string {
	switch {
	case step == PartitionSteps[0].Name:
		// Restore's first step has this name too: a front end showing its
		// stages takes a stage it doesn't have as the current one.
		return StageFind
	case step == PartitionSteps[1].Name:
		return StagePartition
	case step == "Install the bootloader patch":
		return StageBootloader
	case step == "Restart into Apple's firmware", strings.HasPrefix(step, "Flash "), step == "Back up and write":
		return StageWrite
	case step == "Restart", step == "Check that it started":
		return StageCheck
	}
	return StagePrepare
}
