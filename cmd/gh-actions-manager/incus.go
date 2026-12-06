package main

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"text/template"

	incus "github.com/lxc/incus/v6/client"
	"github.com/lxc/incus/v6/shared/api"
	"github.com/lxc/incus/v6/shared/revert"
)

var (
	incusClient incus.InstanceServer
	incusMu     sync.Mutex
)

func incusConnect() error {
	// Setup connection arguments.
	args := &incus.ConnectionArgs{
		TLSClientCert: config.Incus.Client.Certificate,
		TLSClientKey:  config.Incus.Client.Key,
		TLSServerCert: config.Incus.Server.Certificate,
	}

	// Connect to the server.
	c, err := incus.ConnectIncus(config.Incus.Server.URL, args)
	if err != nil {
		return err
	}

	// Set the client.
	incusClient = c.UseProject(config.Incus.Project)

	return nil
}

var incusCloudInitTpl = template.Must(template.New("incusCloudInitTpl").Parse(`#cloud-config
package_update: true
package_upgrade: true

packages:
  - apt-transport-https
  - curl
  - git
  - jq
  - libicu-dev

runcmd:
  - mkdir /actions-runner
  - cd /actions-runner
  - curl -O -L https://github.com/actions/runner/releases/download/v{{ .agentVersion }}/actions-runner-linux-{{ .agentArch }}-{{ .agentVersion }}.tar.gz
  - tar xzf ./actions-runner-linux-{{ .agentArch }}-{{ .agentVersion }}.tar.gz
  - RUNNER_ALLOW_RUNASROOT=1 ./bin/installdependencies.sh
  - RUNNER_ALLOW_RUNASROOT=1 ./config.sh --url https://github.com/{{ .repo }} --token {{ .token }} --ephemeral --labels {{ .labels }}
  - RUNNER_ALLOW_RUNASROOT=1 HOME=/root USER=root SHELL=/bin/bash ./run.sh
  - poweroff
`))

func shellQuote(value string) string {
	// Quote one value for the POSIX shell command embedded in cloud-init.
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func incusUserData(arch string, labels []string, repo string, token string) string {
	// Render the cloud-init data.
	var agentArch string
	switch arch {
	case "amd64":
		agentArch = "x64"
	case "arm64":
		agentArch = "arm64"
	default:
		slog.Error("Unsupported architecture", "arch", arch)

		return ""
	}

	sb := &strings.Builder{}
	err := incusCloudInitTpl.Execute(sb, map[string]any{
		"agentVersion": shellQuote(config.Github.Agent.Version),
		"agentArch":    agentArch,
		"repo":         shellQuote(repo),
		"token":        shellQuote(token),
		"labels":       shellQuote(strings.Join(labels, ",")),
	})
	if err != nil {
		return ""
	}

	return sb.String()
}

func incusSpawnInstance(name string, labels []string, os string, arch string, cpu int, memory string, disk string, repo string, token string) error {
	// Validate local inputs before contacting the daemon.
	if incusClient == nil {
		return errors.New("Incus client is not initialized")
	}
	userData := incusUserData(arch, labels, repo, token)
	if userData == "" {
		return errors.New("failed to render runner cloud-init user data")
	}

	// Setup a reverter.
	reverter := revert.New()
	defer reverter.Fail()

	// Create the instance.
	incusMu.Lock()
	req := api.InstancesPost{
		Source: api.InstanceSource{
			Type:     "image",
			Alias:    fmt.Sprintf("%s/cloud/%s", os, arch),
			Server:   "https://images.linuxcontainers.org",
			Protocol: "simplestreams",
		},
		InstancePut: api.InstancePut{
			Config: map[string]string{
				"limits.cpu":           strconv.Itoa(cpu),
				"limits.memory":        memory,
				"cloud-init.user-data": userData,
			},
			Ephemeral: true,
		},
		Name: name,
		Type: "virtual-machine",
	}

	op, err := incusClient.CreateInstance(req)
	if err != nil {
		incusMu.Unlock()

		return err
	}

	reverter.Add(func() {
		_, _ = incusClient.DeleteInstance(req.Name)
	})

	err = op.Wait()
	if err != nil {
		incusMu.Unlock()

		return err
	}
	incusMu.Unlock()

	// Get the current instance definition.
	inst, etag, err := incusClient.GetInstance(name)
	if err != nil {
		return err
	}

	// Override the disk entry only after verifying the image exposes a root device.
	rootDevice, ok := inst.ExpandedDevices["root"]
	if !ok || rootDevice == nil {
		return errors.New("Incus image has no expanded root device")
	}
	if inst.Devices == nil {
		inst.Devices = make(map[string]map[string]string)
	}
	rootConfig := make(map[string]string, len(rootDevice))
	for key, value := range rootDevice {
		rootConfig[key] = value
	}
	rootConfig["size"] = disk
	inst.Devices["root"] = rootConfig

	// Update the instance config.
	op, err = incusClient.UpdateInstance(name, inst.InstancePut, etag)
	if err != nil {
		return err
	}

	err = op.Wait()
	if err != nil {
		return err
	}

	// Start the instance.
	reqState := api.InstanceStatePut{
		Action: "start",
	}

	incusMu.Lock()
	op, err = incusClient.UpdateInstanceState(name, reqState, "")
	if err != nil {
		incusMu.Unlock()

		return err
	}

	err = op.Wait()
	if err != nil {
		incusMu.Unlock()

		return err
	}

	incusMu.Unlock()

	// We're done.
	reverter.Success()

	return nil
}
