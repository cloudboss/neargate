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
	"encoding/base64"
	"fmt"
	"strings"

	"sigs.k8s.io/yaml"
)

const (
	initScriptDefault = `#!/bin/sh -e
kernel_version=$(uname -r)
mkdir -p /lib/modules/${kernel_version}
mount --bind /.easyto/lib/modules/${kernel_version} /lib/modules/${kernel_version}

mount --bind /.easyto/run /run
mkdir -p /run/runit/supervise
update-service --add /etc/sv/containerd
update-service --add /etc/sv/kubelet-node
update-service --add /etc/sv/neargate-lifecycle-manager
`
)

var (
	kernelModulesDefault = []string{
		"br_netfilter",
		"ip6t_REJECT",
		"ipt_REJECT",
		"nf_conntrack_netlink",
		"nf_nat",
		"nf_tables",
		"nft_chain_nat",
		"nft_compat",
		"overlay",
		"veth",
		"xt_MASQUERADE",
		"xt_REDIRECT",
		"xt_addrtype",
		"xt_comment",
		"xt_connmark",
		"xt_conntrack",
		"xt_mark",
		"xt_nat",
		"xt_nfacct",
		"xt_statistic",
	}
	sysctlsDefault = []NameValue{
		{Name: "net.bridge.bridge-nf-call-iptables", Value: "1"},
		{Name: "net.bridge.bridge-nf-call-ip6tables", Value: "1"},
		{Name: "net.ipv4.ip_forward", Value: "1"},
	}
)

type UserDataConfig struct {
	DebugLogging  bool        `json:"debugLogging"`
	InitScript    string      `json:"initScript"`
	KernelModules []string    `json:"kernelModules"`
	Sysctls       []NameValue `json:"sysctls"`

	caCert []byte
}

type UserData struct {
	Command     []string        `json:"command"`
	Debug       bool            `json:"debug"`
	EnvFrom     []EnvFromSource `json:"env-from"`
	InitScripts []string        `json:"init-scripts"`
	Modules     []string        `json:"modules"`
	Sysctls     []NameValue     `json:"sysctls"`
	Volumes     []Volume        `json:"volumes"`
}

func NewUserData(
	config UserDataConfig,
	clusterName, clusterURL, podName, podNamespace string,
) UserData {
	if len(config.InitScript) == 0 {
		config.InitScript = initScriptDefault
	}
	kernelModules := append(kernelModulesDefault, config.KernelModules...)
	sysctls := append(sysctlsDefault, config.Sysctls...)

	return UserData{
		Command: []string{"/usr/bin/runsvdir", "/etc/service"},
		Debug:   config.DebugLogging,
		EnvFrom: []EnvFromSource{
			{
				IMDS: &IMDSEnvSource{
					Name: "HOSTNAME",
					Path: "hostname",
				},
			},
			{
				IMDS: &IMDSEnvSource{
					Name: "INSTANCE_ID",
					Path: "instance-id",
				},
			},
			{
				IMDS: &IMDSEnvSource{
					Name: "IPV4_ADDRESS",
					Path: "local-ipv4",
				},
			},
		},
		InitScripts: []string{config.InitScript},
		Modules:     kernelModules,
		Sysctls:     sysctls,
		Volumes: []Volume{
			{
				EBS: &EBSVolume{
					Device: "/dev/sdf",
					Mount: MountPoint{
						Destination: "/var/lib/containerd",
						FSType:      "ext4",
						Mode:        "0700",
					},
				},
			},
			{
				Template: &TemplateVolume{
					Content: "{{hostname}}",
					Variables: map[string]any{
						"hostname": "$(HOSTNAME)",
					},
					Mount: MountPoint{
						Destination: "/etc/hostname",
					},
				},
			},
			{
				Template: &TemplateVolume{
					Content: string(config.caCert),
					Mount: MountPoint{
						Destination: "/etc/kubernetes/pki/ca.crt",
					},
				},
			},
			{
				Template: &TemplateVolume{
					Content: "POD_NAME={{.pod_name}}\nPOD_NAMESPACE={{.pod_namespace}}\n",
					Variables: map[string]any{
						"pod_name":      podName,
						"pod_namespace": podNamespace,
					},
					Mount: MountPoint{
						Destination: "/etc/sv/neargate-lifecycle-manager/environment",
					},
				},
			},
			{
				Template: &TemplateVolume{
					Content: bootstrapKubeletConf(clusterName, clusterURL),
					Mount: MountPoint{
						Destination: "/etc/kubernetes/bootstrap-kubelet.conf",
					},
				},
			},
			{
				Template: &TemplateVolume{
					Content: kubeletConfig(),
					Mount: MountPoint{
						Destination: "/var/lib/kubelet/config.yaml",
					},
				},
			},
			{
				Template: &TemplateVolume{
					Content: `KUBELET_KEIGHTS_ARGS="` + kubeletKeightsArgs() + `"`,
					Variables: map[string]any{
						"instance_id":  "$(INSTANCE_ID)",
						"ipv4_address": "$(IPV4_ADDRESS)",
					},
					Mount: MountPoint{
						Destination: "/var/lib/kubelet/keights-flags.env",
					},
				},
			},
		},
	}
}

func kubeletKeightsArgs() string {
	args := []string{
		"--node-ip={{ipv4_address}}",
		"--node-labels=neargate.cloudboss.co/managed=true,neargate.cloudboss.co/instance-id={{instance_id}}",
		"--register-with-taints=neargate.cloudboss.co/managed=true:NoSchedule",
	}
	return fmt.Sprintf(strings.Join(args, " "))
}

func kubeletConfig() string {
	return `apiVersion: kubelet.config.k8s.io/v1beta1
authentication:
  anonymous:
    enabled: false
  cacheTTL: 0s
  webhook:
    enabled: true
  x509:
    clientCAFile: /etc/kubernetes/pki/ca.crt
authorization:
  mode: Webhook
  webhook:
    cacheAuthorizedTTL: 0s
    cacheUnauthorizedTTL: 0s
cgroupDriver: cgroupfs
clusterDNS:
  - 10.96.0.10
clusterDomain: cluster.local
containerRuntimeEndpoint: unix:///run/containerd/containerd.sock
healthzBindAddress: 127.0.0.1
healthzPort: 10248
kind: KubeletConfiguration
memorySwap:
  swapBehavior: NoSwap
rotateCertificates: true`
}

func bootstrapKubeletConf(clusterName, clusterURL string) string {
	return fmt.Sprintf(`apiVersion: v1
clusters:
  - cluster:
      certificate-authority: /etc/kubernetes/pki/ca.crt
      server: %s
    name: kubernetes
contexts:
  - context:
      cluster: kubernetes
      user: aws
    name: aws
current-context: aws
kind: Config
users:
  - name: aws
    user:
      exec:
        apiVersion: client.authentication.k8s.io/v1beta1
        args:
          - token
          - -i
          - %s
        command: /usr/local/bin/aws-iam-authenticator`, clusterURL, clusterName)
}

func (u UserData) Render() (string, error) {
	yamlBytes, err := yaml.Marshal(u)
	if err != nil {
		return "", fmt.Errorf("unable to render user data to yaml: %w", err)
	}
	return base64.StdEncoding.EncodeToString(yamlBytes), nil
}

type NameValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type EnvFromSource struct {
	IMDS *IMDSEnvSource `json:"imds,omitempty"`
}

type IMDSEnvSource struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type Volume struct {
	EBS      *EBSVolume      `json:"ebs,omitempty"`
	S3       *S3Volume       `json:"s3,omitempty"`
	SSM      *SSMVolume      `json:"ssm,omitempty"`
	Template *TemplateVolume `json:"template,omitempty"`
}

type EBSVolume struct {
	Device string     `json:"device"`
	Mount  MountPoint `json:"mount"`
}

type S3Volume struct {
	Bucket    string     `json:"bucket"`
	KeyPrefix string     `json:"key-prefix"`
	Mount     MountPoint `json:"mount"`
}

type SSMVolume struct {
	Path  string     `json:"path"`
	Mount MountPoint `json:"mount"`
}

type TemplateVolume struct {
	Content   string         `json:"content"`
	Variables map[string]any `json:"variables,omitempty"`
	Mount     MountPoint     `json:"mount"`
}

type MountPoint struct {
	Destination string `json:"destination"`
	FSType      string `json:"fs-type,omitempty"`
	Mode        string `json:"mode,omitempty"`
}
