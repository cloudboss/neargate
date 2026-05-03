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

package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"

	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

const (
	AnnotationEnabled                    = "neargate.cloudboss.co/enabled"
	AnnotationContainerdVolumeDevice     = "neargate.cloudboss.co/containerd-volume-device"
	AnnotationContainerdVolumeIops       = "neargate.cloudboss.co/containerd-volume-iops"
	AnnotationContainerdVolumeSizeGB     = "neargate.cloudboss.co/containerd-volume-size-gb"
	AnnotationContainerdVolumeSnapshotID = "neargate.cloudboss.co/containerd-volume-snapshot-id"
	AnnotationContainerdVolumeThroughput = "neargate.cloudboss.co/containerd-volume-throughput"
	AnnotationContainerdVolumeType       = "neargate.cloudboss.co/containerd-volume-type"
	AnnotationInstanceID                 = "neargate.cloudboss.co/instance-id"
	AnnotationInstanceType               = "neargate.cloudboss.co/instance-type"
	AnnotationSSHKeyName                 = "neargate.cloudboss.co/ssh-key-name"

	LabelManaged    = "neargate.cloudboss.co/managed"
	LabelInstanceID = "neargate.cloudboss.co/instance-id"

	TagPodName      = "neargate.cloudboss.co/pod-name"
	TagPodNamespace = "neargate.cloudboss.co/pod-namespace"
	TagClusterName  = "neargate.cloudboss.co/cluster-name"

	containerdVolumeDeviceDefault       = "/dev/sdf"
	containerdVolumeSizeGBDefault int32 = 10
	containerdVolumeTypeDefault         = ec2types.VolumeType("gp3")
)

type Config struct {
	AMIID                      string              `json:"amiID"`
	ClusterName                string              `json:"clusterName"`
	ContainerdVolumeDevice     string              `json:"containerdVolumeDevice"`
	ContainerdVolumeIops       *int32              `json:"containerdVolumeIops"`
	ContainerdVolumeSizeGB     *int32              `json:"containerdVolumeSizeGB"`
	ContainerdVolumeSnapshotID *string             `json:"containerdVolumeSnapshotID"`
	ContainerdVolumeThroughput *int32              `json:"containerdVolumeThroughput"`
	ContainerdVolumeType       ec2types.VolumeType `json:"containerdVolumeType"`
	IAMInstanceProfileARN      string              `json:"iamInstanceProfileARN"`
	InstanceType               string              `json:"instanceType"`
	Region                     string              `json:"region"`
	SecurityGroupIDs           []string            `json:"securityGroupIDs"`
	SSHKeyName                 *string             `json:"sshKeyName"`
	SubnetsByZone              map[string]string   `json:"subnetsByZone"`
	UserDataConfig             UserDataConfig      `json:"userDataConfig"`

	subnetIDs []string
}

func (c Config) AnySubnetID() (string, error) {
	if len(c.subnetIDs) == 0 {
		return "", fmt.Errorf("no subnets configured")
	}
	return c.subnetIDs[rand.IntN(len(c.subnetIDs))], nil
}

func ConfigFromFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("reading config file: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parsing config file: %w", err)
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}

	if len(cfg.ContainerdVolumeDevice) == 0 {
		cfg.ContainerdVolumeDevice = containerdVolumeDeviceDefault
	}
	if cfg.ContainerdVolumeSizeGB == nil && cfg.ContainerdVolumeSnapshotID == nil {
		cfg.ContainerdVolumeSizeGB = ptr(containerdVolumeSizeGBDefault)
	}
	if len(cfg.ContainerdVolumeType) == 0 {
		cfg.ContainerdVolumeType = containerdVolumeTypeDefault
	}
	if len(cfg.UserDataConfig.InitScript) == 0 {
		cfg.UserDataConfig.InitScript = initScriptDefault
	}
	if len(cfg.UserDataConfig.KernelModules) == 0 {
		cfg.UserDataConfig.KernelModules = kernelModulesDefault
	}
	if len(cfg.UserDataConfig.S3PathKubeletBootstrapKubeconfig) == 0 {
		s3Path := fmt.Sprintf("keights/%s/node/bootstrap-kubelet.conf", cfg.ClusterName)
		cfg.UserDataConfig.S3PathKubeletBootstrapKubeconfig = s3Path
	}
	if len(cfg.UserDataConfig.S3PathKubeletConfig) == 0 {
		s3Path := fmt.Sprintf("keights/%s/node/kubelet-config.yaml", cfg.ClusterName)
		cfg.UserDataConfig.S3PathKubeletConfig = s3Path
	}
	if len(cfg.UserDataConfig.SSMPathCACert) == 0 {
		ssmPath := fmt.Sprintf("/keights/%s/cluster/ca.crt", cfg.ClusterName)
		cfg.UserDataConfig.SSMPathCACert = ssmPath
	}
	if len(cfg.UserDataConfig.Sysctls) == 0 {
		cfg.UserDataConfig.Sysctls = sysctlsDefault
	}

	cfg.subnetIDs = make([]string, 0, len(cfg.SubnetsByZone))
	for _, subnetID := range cfg.SubnetsByZone {
		cfg.subnetIDs = append(cfg.subnetIDs, subnetID)
	}

	return cfg, nil
}

// UserData generates user data for a neargate node
func (c Config) UserData(podName, podNamespace string) (string, error) {
	userData := NewUserData(c.UserDataConfig, podName, podNamespace)
	return userData.Render()
}

func (c Config) validate() error {
	var errs error = nil
	if len(c.AMIID) == 0 {
		errs = errors.Join(errors.New("amiID is required"))
	}
	if len(c.ClusterName) == 0 {
		errs = errors.Join(errors.New("clusterName is required"))
	}
	if len(c.IAMInstanceProfileARN) == 0 {
		errs = errors.Join(errors.New("iamInstanceProfileARN is required"))
	}
	if len(c.InstanceType) == 0 {
		errs = errors.Join(errors.New("instanceType is required"))
	}
	if len(c.Region) == 0 {
		errs = errors.Join(errors.New("region is required"))
	}
	if len(c.SecurityGroupIDs) == 0 {
		errs = errors.Join(errors.New("securityGroupIDs is required"))
	}
	if len(c.SubnetsByZone) == 0 {
		errs = errors.Join(errors.New("subnetsByZone is required"))
	}
	if len(c.UserDataConfig.ArtifactBucketName) == 0 {
		errs = errors.Join(errors.New("userDataConfig.artifactBucketName is required"))
	}
	return errs
}

func ptr[T any](in T) *T {
	return &in
}
