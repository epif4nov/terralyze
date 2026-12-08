terraform {
  required_version = "= 1.10.5"
}

resource "terraform_data" "worker" {
  for_each = toset(["blue", "green"])
  input    = { name = each.key, settings = { ports = [8080, 8081] } }
}

resource "terraform_data" "summary" {
  input = { for name, worker in terraform_data.worker : name => worker.output }
}

output "workers" {
  value = terraform_data.summary.output
}
