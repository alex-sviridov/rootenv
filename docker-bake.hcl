# Images published by .github/workflows/images.yml. A new service also goes into skaffold.yaml.

variable "REGISTRY" {
  default = "ghcr.io/alex-sviridov/rootenv"
}

# Comma-separated
variable "TAGS" {
  default = "dev"
}

group "default" {
  targets = ["image"]
}

target "image" {
  matrix = {
    image = [
      { name = "frontend", context = "services/frontend", dockerfile = "Dockerfile" },
      { name = "backend", context = "services/backend", dockerfile = "Dockerfile" },
      { name = "labenv-operator", context = "services/labenv-operator", dockerfile = "Dockerfile" },
      { name = "attempt-controller", context = "services/attempt-controller", dockerfile = "Dockerfile" },
      { name = "relay-exec", context = "services/relay", dockerfile = "exec/Dockerfile" },
      { name = "relay-grader", context = "services/relay", dockerfile = "grader/Dockerfile" },
      { name = "labs-sync", context = ".", dockerfile = "scripts/Dockerfile" },
      { name = "lab/ubuntu-sshd", context = "labs/images/ubuntu-sshd", dockerfile = "Dockerfile" },
    ]
  }
  name       = replace(image.name, "/", "-")
  context    = image.context
  dockerfile = image.dockerfile
  tags       = [for tag in split(",", TAGS) : "${REGISTRY}/${image.name}:${tag}"]
  labels = {
    "org.opencontainers.image.source" = "https://github.com/alex-sviridov/rootenv"
  }
}
