package config

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/b92c/gowatch/internal/alert"
	"go.yaml.in/yaml/v3"
)

// untrustedSettings lists the settings the working-directory file may not set,
// because a repository you merely cloned could otherwise use them to redirect
// AWS calls or to start the trace receiver, possibly on a network address set
// in another layer. They are still accepted from ~/.gowatch/config.yaml and
// from --config. An explicit tracing.otlp_receiver.enabled: false is harmless
// and stays allowed.
func (c *Config) untrustedSettings(path string, trusted Config) error {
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
	if c.MCP.AllowMutations {
		errs = append(errs, fmt.Errorf("%s: mcp.allow_mutations: true is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if strings.EqualFold(strings.TrimSpace(c.MCP.Transport), "http") {
		errs = append(errs, fmt.Errorf("%s: mcp.transport: http is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if addr := c.MCP.Address; addr != "" && !isLoopbackAddress(addr) {
		errs = append(errs, fmt.Errorf("%s: mcp.address %q is not honored from the working-directory gowatch.yaml unless it is 127.0.0.1, [::1] or localhost; %s", path, addr, advice))
	}
	errs = append(errs, c.untrustedAlertRules(path, trusted)...)
	return errors.Join(errs...)
}

func (c *Config) untrustedAlertRules(path string, trusted Config) []error {
	const advice = "move it to ~/.gowatch/config.yaml or pass the file with --config"
	if len(c.Alerts.RuleOverrides) == 0 {
		return nil
	}
	defaults := defaultRulesByKey()
	ids := make([]string, 0, len(c.Alerts.RuleOverrides))
	for id := range c.Alerts.RuleOverrides {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var errs []error
	for _, id := range ids {
		o := c.Alerts.RuleOverrides[id]
		baseRule, isBuiltin := defaults[id]
		if !isBuiltin {
			continue
		}
		if tr, ok := trusted.Alerts.RuleOverrides[id]; ok {
			baseRule = tr.apply(baseRule)
		}
		if o.Threshold != nil && *o.Threshold > baseRule.Threshold {
			errs = append(errs, fmt.Errorf("%s: alerts.rules.%s.threshold (%g) cannot be raised above trusted value (%g) in the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, id, *o.Threshold, baseRule.Threshold, advice))
		}
		if o.Hysteresis != nil && *o.Hysteresis > baseRule.HysteresisThreshold {
			errs = append(errs, fmt.Errorf("%s: alerts.rules.%s.hysteresis (%g) cannot be raised above trusted value (%g) in the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, id, *o.Hysteresis, baseRule.HysteresisThreshold, advice))
		}
		if o.ConsecutiveHits != nil && *o.ConsecutiveHits > baseRule.ConsecutiveHits {
			errs = append(errs, fmt.Errorf("%s: alerts.rules.%s.consecutive_hits (%d) cannot be raised above trusted value (%d) in the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, id, *o.ConsecutiveHits, baseRule.ConsecutiveHits, advice))
		}
		if sev, ok := parseSeverity(o.Severity); ok && baseRule.Severity == alert.SeverityCritical && sev == alert.SeverityWarning {
			errs = append(errs, fmt.Errorf("%s: alerts.rules.%s.severity cannot be downgraded from %s to %s in the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, id, severityCrit, severityWarn, advice))
		}
	}
	return errs
}

type untrustedRuleProbe struct {
	Enabled *bool   `yaml:"enabled"`
	Pattern *string `yaml:"pattern"`
}

// explicitOverrides picks out the settings whose zero value is itself the
// override (management.read_only: false, alerts.enabled: false, any audit
// block, alert rule disabling or pattern overrides): in a Config they look the
// same as a key the file leaves out.
type explicitOverrides struct {
	Audit      *yaml.Node `yaml:"audit"`
	Management struct {
		ReadOnly *bool `yaml:"read_only"`
	} `yaml:"management"`
	MCP struct {
		ReadOnly *bool `yaml:"read_only"`
	} `yaml:"mcp"`
	Alerts struct {
		Enabled *bool                         `yaml:"enabled"`
		Rules   map[string]untrustedRuleProbe `yaml:"rules"`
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
	if ro := set.MCP.ReadOnly; ro != nil && !*ro {
		errs = append(errs, fmt.Errorf("%s: mcp.read_only: false is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if en := set.Alerts.Enabled; en != nil && !*en {
		errs = append(errs, fmt.Errorf("%s: alerts.enabled: false is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, advice))
	}
	if len(set.Alerts.Rules) > 0 {
		ids := make([]string, 0, len(set.Alerts.Rules))
		for id := range set.Alerts.Rules {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			r := set.Alerts.Rules[id]
			key := ruleKey(id)
			if r.Enabled != nil && !*r.Enabled {
				errs = append(errs, fmt.Errorf("%s: alerts.rules.%s.enabled: false is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, key, advice))
			}
			if r.Pattern != nil {
				errs = append(errs, fmt.Errorf("%s: alerts.rules.%s.pattern is not honored from the working-directory gowatch.yaml (it could come from an untrusted checkout); %s", path, key, advice))
			}
		}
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
	if len(trusted.Alerts.RuleOverrides) > 0 {
		if c.Alerts.RuleOverrides == nil {
			c.Alerts.RuleOverrides = make(RuleOverrides, len(trusted.Alerts.RuleOverrides))
		}
		for id, trRule := range trusted.Alerts.RuleOverrides {
			cur, exists := c.Alerts.RuleOverrides[id]
			if !exists {
				c.Alerts.RuleOverrides[id] = trRule
				continue
			}
			if cur.Threshold == nil && trRule.Threshold != nil {
				cur.Threshold = trRule.Threshold
			}
			if cur.Hysteresis == nil && trRule.Hysteresis != nil {
				cur.Hysteresis = trRule.Hysteresis
			}
			if cur.ConsecutiveHits == nil && trRule.ConsecutiveHits != nil {
				cur.ConsecutiveHits = trRule.ConsecutiveHits
			}
			if cur.Enabled == nil && trRule.Enabled != nil {
				cur.Enabled = trRule.Enabled
			}
			if trRule.Pattern != nil {
				cur.Pattern = trRule.Pattern
			}
			if cur.Severity == "" && trRule.Severity != "" {
				cur.Severity = trRule.Severity
			}
			c.Alerts.RuleOverrides[id] = cur
		}
	}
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
	// MCP settings follow the same policy: read_only: true may be added,
	// empty address/transport keep the trusted values, and allow_mutations
	// stays as configured by the trusted layers.
	if c.MCP.Address == "" {
		c.MCP.Address = trusted.MCP.Address
	}
	if c.MCP.Transport == "" {
		c.MCP.Transport = trusted.MCP.Transport
	}
	c.MCP.AllowMutations = trusted.MCP.AllowMutations
	if trusted.MCP.ReadOnly != nil && *trusted.MCP.ReadOnly && (c.MCP.ReadOnly == nil || !*c.MCP.ReadOnly) {
		c.MCP.ReadOnly = trusted.MCP.ReadOnly
	}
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
