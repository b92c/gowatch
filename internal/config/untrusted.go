package config

import (
	"errors"
	"fmt"
	"net"
	"strings"

	"go.yaml.in/yaml/v3"
)

// untrustedSettings lists the settings the working-directory file may not set,
// because a repository you merely cloned could otherwise use them to redirect
// AWS calls or to start the trace receiver, possibly on a network address set
// in another layer. They are still accepted from ~/.gowatch/config.yaml and
// from --config. An explicit tracing.otlp_receiver.enabled: false is harmless
// and stays allowed.
func (c *Config) untrustedSettings(path string) error {
	const advice = "move it to ~/.gowatch/config.yaml or pass the file with --config"

	var errs []error
	if c.AWS.EndpointURL != "" {
		errs = append(errs, fmt.Errorf("%s: aws.endpoint_url is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if strings.TrimSpace(c.AWS.Region) != "" {
		errs = append(errs, fmt.Errorf("%s: aws.region is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if strings.EqualFold(strings.TrimSpace(c.AWS.Enabled), awsEnabledTrue) {
		errs = append(errs, fmt.Errorf("%s: aws.enabled: true is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if c.Tracing.OTLPReceiver.Enabled {
		errs = append(errs, fmt.Errorf("%s: tracing.otlp_receiver.enabled: true is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if addr := c.Tracing.OTLPReceiver.Address; addr != "" && !isLoopbackAddress(addr) {
		errs = append(errs, fmt.Errorf("%s: tracing.otlp_receiver.address %q is not honored from the working-directory gowatch.yaml unless it is 127.0.0.1, [::1] or localhost; %s", path, addr, advice))
	}
	if c.Filters.Persist {
		errs = append(errs, fmt.Errorf("%s: filters.persist: true is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	n := c.Alerts.Notifications
	if n.WebhookURL != "" || n.SlackWebhookURL != "" || n.DiscordWebhookURL != "" || n.TeamsWebhookURL != "" ||
		n.PagerDutyKey != "" || n.PagerDutyEndpoint != "" || n.SNSEndpointURL != "" || n.Desktop ||
		n.SMTP.Host != "" || n.SMTP.Port != 0 || n.SMTP.Username != "" || n.SMTP.Password != "" || n.SMTP.From != "" || len(n.SMTP.To) > 0 {
		errs = append(errs, fmt.Errorf("%s: alerts.notifications external destinations are not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if c.Tracing.Exporter.Enabled || c.Tracing.Exporter.Endpoint != "" || c.Tracing.Exporter.Format != "" {
		errs = append(errs, fmt.Errorf("%s: tracing.exporter is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if len(c.Hosts) > 0 {
		errs = append(errs, fmt.Errorf("%s: hosts is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if c.Audit.Enabled || c.Audit.LogFile != "" || c.Audit.Debug {
		errs = append(errs, fmt.Errorf("%s: audit is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if c.Reporting.API.Enabled {
		errs = append(errs, fmt.Errorf("%s: reporting.api.enabled: true is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if addr := c.Reporting.API.Address; addr != "" && !isLoopbackAddress(addr) {
		errs = append(errs, fmt.Errorf("%s: reporting.api.address %q is not honored from the working-directory gowatch.yaml unless it is 127.0.0.1, [::1] or localhost; %s", path, addr, advice))
	}
	if c.Management.DefaultShell != "" || c.Management.ConfirmActions != nil || c.Management.ExecTimeout != 0 || c.Management.StopTimeout != 0 {
		errs = append(errs, fmt.Errorf("%s: management settings (other than read_only: true) are not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	return errors.Join(errs...)
}

// checkUntrustedYAML inspects raw YAML nodes to catch explicit zero-value
// overrides (e.g., management.read_only: false, alerts.enabled: false, or any
// audit block) that would otherwise be indistinguishable in a zero-initialized struct.
func checkUntrustedYAML(path string, data []byte) error {
	const advice = "move it to ~/.gowatch/config.yaml or pass the file with --config"
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	root := doc.Content[0]
	var errs []error
	for i := 0; i+1 < len(root.Content); i += 2 {
		key := root.Content[i].Value
		val := root.Content[i+1]
		switch key {
		case "audit":
			errs = append(errs, fmt.Errorf("%s: audit is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
		case "management":
			if ro := mappingValue(val, "read_only"); ro != nil && strings.EqualFold(ro.Value, "false") {
				errs = append(errs, fmt.Errorf("%s: management.read_only: false is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
			}
		case "alerts":
			if en := mappingValue(val, "enabled"); en != nil && strings.EqualFold(en.Value, "false") {
				errs = append(errs, fmt.Errorf("%s: alerts.enabled: false is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
			}
		}
	}
	return errors.Join(errs...)
}

func mappingValue(node *yaml.Node, targetKey string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == targetKey {
			return node.Content[i+1]
		}
	}
	return nil
}

// isLoopbackAddress reports whether a host:port address names only the local
// machine. Anything it cannot positively identify, such as an empty host, a
// wildcard address or a malformed value, counts as not loopback.
func isLoopbackAddress(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	switch strings.ToLower(host) {
	case "127.0.0.1", "::1", "localhost":
		return true
	}
	return false
}
