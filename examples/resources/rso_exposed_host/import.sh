# Import a published host by its name. The password of basic_auth is never
# returned: it is sent again on the next apply.
terraform import rso_exposed_host.shop shop.example.org
