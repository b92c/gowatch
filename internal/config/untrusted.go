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

// explicitOverrides picks out the settings whose zero value is itself the
// override (management.read_only: false, alerts.enabled: false, any audit
// block): in a Config they look the same as a key the file leaves out.
type explicitOverrides struct {
	Audit      *yaml.Node `yaml:"audit"`
	Management struct {
		ReadOnly *bool `yaml:"read_only"`
	} `yaml:"management"`
	Alerts struct {
		Enabled *bool `yaml:"enabled"`
	} `yaml:"alerts"`
}

// checkUntrustedYAML rejects those overrides. It decodes the file the way the
// loader does, so every spelling of false (off, no, n), a merge key and an
// alias are all seen as the value they produce.
func checkUntrustedYAML(path string, data []byte) error {
	const advice = "move it to ~/.gowatch/config.yaml or pass the file with --config"
	var set explicitOverrides
	if err := yaml.Unmarshal(data, &set); err != nil {
		return decodeError(path, err)
	}
	var errs []error
	if set.Audit != nil {
		errs = append(errs, fmt.Errorf("%s: audit is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if ro := set.Management.ReadOnly; ro != nil && !*ro {
		errs = append(errs, fmt.Errorf("%s: management.read_only: false is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if en := set.Alerts.Enabled; en != nil && !*en {
		errs = append(errs, fmt.Errorf("%s: alerts.enabled: false is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	return errors.Join(errs...)
}

// keepTrusted puts the protected settings back as the trusted layers left
// them. untrustedSettings has already rejected every value the
// working-directory file set there, so what differs now is a value it cleared
// (an empty string, an empty list, false), which must not win either.
func (c *Config) keepTrusted(trusted Config) {
	c.AWS.Region, c.AWS.EndpointURL = trusted.AWS.Region, trusted.AWS.EndpointURL
	// aws.enabled: false is not handed back to auto-detection.
	if strings.EqualFold(strings.TrimSpace(trusted.AWS.Enabled), awsEnabledFalse) {
		c.AWS.Enabled = trusted.AWS.Enabled
	}
	c.Tracing.Exporter = trusted.Tracing.Exporter
	c.Hosts = trusted.Hosts
	c.Audit = trusted.Audit
	c.Alerts.Notifications = trusted.Alerts.Notifications
	c.Alerts.Enabled = c.Alerts.Enabled || trusted.Alerts.Enabled
	// A loopback listen address is allowed, an empty one is not a choice.
	if c.Reporting.API.Address == "" {
		c.Reporting.API.Address = trusted.Reporting.API.Address
	}
	if c.Tracing.OTLPReceiver.Address == "" {
		c.Tracing.OTLPReceiver.Address = trusted.Tracing.OTLPReceiver.Address
	}
	// read_only: true is the one management setting the file may add.
	readOnly := c.Management.ReadOnly || trusted.Management.ReadOnly
	c.Management = trusted.Management
	c.Management.ReadOnly = readOnly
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
