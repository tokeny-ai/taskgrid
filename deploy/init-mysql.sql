-- TaskGrid Production MySQL 8.0 Logical Database Initialization (D08 v1.1.0 §5.3.1)
-- Usage:
--   export TKG_MYSQL_MIGRATOR_PASSWORD="<strong-random-32b>"
--   export TKG_MYSQL_APP_PASSWORD="<strong-random-32b>"
--   envsubst '${TKG_MYSQL_MIGRATOR_PASSWORD} ${TKG_MYSQL_APP_PASSWORD}' < deploy/init-mysql.sql | mysql -h <rds-host> -u <admin> -p

CREATE DATABASE IF NOT EXISTS tokeny_taskgrid
  CHARACTER SET utf8mb4
  COLLATE utf8mb4_bin;

-- 1. Deployment migration account (used only during schema upgrades, TLS required)
CREATE USER IF NOT EXISTS 'taskgrid_migrator'@'%' IDENTIFIED BY '${TKG_MYSQL_MIGRATOR_PASSWORD}' REQUIRE SSL;
ALTER USER 'taskgrid_migrator'@'%' IDENTIFIED BY '${TKG_MYSQL_MIGRATOR_PASSWORD}' REQUIRE SSL;
GRANT SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, INDEX, REFERENCES
  ON tokeny_taskgrid.* TO 'taskgrid_migrator'@'%';

-- 2. Least-privilege runtime application account (zero DDL privileges, TLS required)
CREATE USER IF NOT EXISTS 'taskgrid_app'@'%' IDENTIFIED BY '${TKG_MYSQL_APP_PASSWORD}' REQUIRE SSL;
ALTER USER 'taskgrid_app'@'%' IDENTIFIED BY '${TKG_MYSQL_APP_PASSWORD}' REQUIRE SSL;
GRANT SELECT, INSERT, UPDATE, DELETE
  ON tokeny_taskgrid.* TO 'taskgrid_app'@'%';

-- Optional (recommended on MySQL 8.0 RDS with partial_revokes=ON after initial --migrate creates tkg_audit_logs):
-- REVOKE UPDATE, DELETE ON tokeny_taskgrid.tkg_audit_logs FROM 'taskgrid_app'@'%';

FLUSH PRIVILEGES;
