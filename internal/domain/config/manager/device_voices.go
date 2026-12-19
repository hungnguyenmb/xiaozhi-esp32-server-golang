package manager

import (
	"context"
	"errors"

	"xiaozhi-esp32-server-golang/internal/components/http"
	"xiaozhi-esp32-server-golang/internal/domain/config/types"
)

func (c *ConfigManager) RobotVoices(ctx context.Context) ([]types.RobotVoice, error) {
	var result struct {
		Voices []types.RobotVoice `json:"voices"`
	}
	err := c.client.DoRequest(ctx, http.RequestOptions{Method: "GET", Path: "/api/internal/device/voices", Response: &result})
	return result.Voices, err
}

func (c *ConfigManager) SaveRobotPreference(ctx context.Context, device, agent, kind, value string) error {
	var result struct {
		Saved bool `json:"saved"`
	}
	err := c.client.DoRequest(ctx, http.RequestOptions{Method: "POST", Path: "/api/internal/device/preferences",
		Body: map[string]string{"device_id": device, "agent_id": agent, "kind": kind, "value": value}, Response: &result})
	if err != nil {
		return err
	}
	if !result.Saved {
		return errors.New("device preference not saved")
	}
	return nil
}
