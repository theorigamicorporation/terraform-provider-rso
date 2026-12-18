# Import a cluster by its name. Requests and limits are not read back and come
# from the configuration on the next apply.
terraform import rso_postgres_cluster.db tf-example-db
