package dto

import "dev_orchestrator/internal/enum"

// Approval records one accepted card action.
type Approval struct {
	TaskID         int
	Action         enum.Action
	OperatorOpenID string
	TaskRev        int
	ReqVersion     *int
	HeadSha        string
	Input          string
}
