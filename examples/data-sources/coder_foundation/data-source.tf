provider "coder" {}

data "coder_foundation" "current" {}

resource "coder_agent" "dev" {
  os   = "linux"
  arch = "amd64"
  env = {
    npm_config_registry = data.coder_foundation.current.outputs.npm_registry_url
    # Sensitive outputs stay redacted in plans and logs.
    DATABASE_URL = data.coder_foundation.current.sensitive_outputs.database_url
  }
}

# Outputs keep their Terraform types, so a map(string) output can be used in
# for_each without nonsensitive().
resource "coder_env" "namespace" {
  for_each = data.coder_foundation.current.outputs.namespaces
  agent_id = coder_agent.dev.id
  name     = "NAMESPACE_${upper(each.key)}"
  value    = each.value
}

# Referencing an output the foundation does not define is an error. Use try()
# for outputs that may be absent, such as when no foundation is attached.
resource "coder_env" "log_level" {
  agent_id = coder_agent.dev.id
  name     = "LOG_LEVEL"
  value    = try(data.coder_foundation.current.outputs.log_level, "info")
}
