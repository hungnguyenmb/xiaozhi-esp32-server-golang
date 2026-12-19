package types

type RobotVoice struct {
	ID     string `json:"value"`
	Name   string `json:"label"`
	Gender string `json:"gender"`
	Region string `json:"region"`
}
