# Import an app by its name. Only the name and the image are read back; port,
# env, requests, limits and scale come from the configuration on the next apply.
terraform import rso_app.hello tf-example-hello
