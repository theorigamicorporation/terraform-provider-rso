resource "rso_instance_firewall" "web" {
  vmid       = rso_instance.web.vmid
  policy_in  = "DROP"
  policy_out = "ACCEPT"

  rules = [
    {
      direction         = "IN"
      action            = "ACCEPT"
      protocol          = "TCP"
      source            = "203.0.113.0/24"
      destination_ports = "22"
      comment           = "SSH from the office"
    },
    {
      direction         = "IN"
      action            = "ACCEPT"
      protocol          = "TCP"
      destination_ports = "80,443"
    },
  ]
}
