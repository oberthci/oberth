package secretstore

func (c Config) resources(accessor string) []Change {
	return append([]Change{
		{Path: "/auth/" + c.AuthMount + "/config", Value: map[string]any{"kubernetes_host": "https://kubernetes.default.svc", "disable_local_ca_jwt": false}},
		c.writerPolicy(),
		{Path: "/sys/policies/acl/" + c.StepRole, Value: map[string]any{"policy": "path \"" + c.Mount + "/steps/{{identity.entity.aliases." + accessor + ".metadata.service_account_name}}/*\" { capabilities = [\"read\"] }\npath \"auth/token/revoke-self\" { capabilities = [\"update\"] }"}},
		{Path: "/auth/" + c.AuthMount + "/role/" + c.WriterRole, Value: c.role(c.ServerAccount, c.ServerNamespace, c.WriterRole)},
		{Path: "/auth/" + c.AuthMount + "/role/" + c.StepRole, Value: c.role("*", c.PipelineNamespace, c.StepRole)},
	}, c.backupResources()...)
}

func (c Config) writerPolicy() Change {
	return Change{Path: "/sys/policies/acl/" + c.WriterRole, Value: map[string]any{"policy": "path \"" + c.Mount + "/steps/+/*\" { capabilities = [\"create\", \"update\", \"delete\", \"list\"] }\npath \"auth/token/revoke-self\" { capabilities = [\"update\"] }"}}
}

func (c Config) role(account, namespace, policy string) map[string]any {
	return map[string]any{
		"bound_service_account_namespace_selector": "",
		"token_no_default_policy":                  true,
		"alias_name_source":                        "serviceaccount_uid",
		"token_ttl":                                600, "token_max_ttl": 600,
		"bound_service_account_names":      []string{account},
		"bound_service_account_namespaces": []string{namespace},
		"token_policies":                   []string{policy},
		"audience":                         c.Audience,
	}
}
