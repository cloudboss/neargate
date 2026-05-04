// Copyright © 2026 Joseph Wright <joseph@cloudboss.co>
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package controller

import (
	"encoding/json"
	"fmt"
	"os"

	ngconfig "github.com/cloudboss/neargate/internal/config"
)

const (
	FinalizerName = ngconfig.AnnotationEnabled + "/cleanup"

	configPathDefault    = "/etc/neargate/controller-config.json"
	schedulerNameDefault = "neargate-scheduler"
	webhookPortDefault   = 8443
)

type ControllerConfig struct {
	TLSCertFile   string `json:"tlsCertFile"`
	TLSKeyFile    string `json:"tlsKeyFile"`
	WebhookPort   int    `json:"webhookPort"`
	SchedulerName string `json:"schedulerName"`
}

func ConfigFromFile(path string) (ControllerConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ControllerConfig{}, fmt.Errorf("reading controller config file: %w", err)
	}

	var cfg ControllerConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return ControllerConfig{}, fmt.Errorf("parsing controller config file: %w", err)
	}

	if cfg.WebhookPort == 0 {
		cfg.WebhookPort = webhookPortDefault
	}
	if len(cfg.SchedulerName) == 0 {
		cfg.SchedulerName = schedulerNameDefault
	}

	if err := cfg.validate(); err != nil {
		return ControllerConfig{}, err
	}

	return cfg, nil
}

func (c ControllerConfig) validate() error {
	if len(c.TLSCertFile) == 0 {
		return fmt.Errorf("tlsCertFile is required")
	}
	if len(c.TLSKeyFile) == 0 {
		return fmt.Errorf("tlsKeyFile is required")
	}
	return nil
}

func configPath() string {
	if path := os.Getenv("NEARGATE_CONTROLLER_CONFIG_PATH"); path != "" {
		return path
	}
	return configPathDefault
}
