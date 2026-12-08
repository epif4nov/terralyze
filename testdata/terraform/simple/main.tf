terraform {
  required_version = "= 1.10.5"
}

resource "terraform_data" "demo" {
  input = "local-example"
}
