CREATE TABLE organizations (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), name text NOT NULL,
 contact text NOT NULL DEFAULT '', status text NOT NULL DEFAULT 'active' CHECK(status IN ('active','disabled')),
 balance_microusd bigint NOT NULL DEFAULT 0 CHECK(balance_microusd>=0),
 multiplier_ppm bigint CHECK(multiplier_ppm BETWEEN 1 AND 100000000),
 model_allowlist text[] NOT NULL DEFAULT '{}', created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE users ADD COLUMN organization_id uuid REFERENCES organizations(id);
ALTER TABLE users ADD COLUMN must_change_password boolean NOT NULL DEFAULT false;
ALTER TABLE users ADD CONSTRAINT users_org_identity UNIQUE(organization_id,id);
ALTER TABLE users ADD CONSTRAINT users_org_not_platform_admin CHECK(organization_id IS NULL OR role='user');
CREATE TABLE organization_members (
 organization_id uuid NOT NULL REFERENCES organizations(id), user_id uuid NOT NULL UNIQUE,
 role text NOT NULL CHECK(role IN ('admin','employee')),
 status text NOT NULL DEFAULT 'active' CHECK(status IN ('active','disabled')),
 spending_limit_microusd bigint NOT NULL DEFAULT 0 CHECK(spending_limit_microusd>=0),
 spent_microusd bigint NOT NULL DEFAULT 0 CHECK(spent_microusd>=0),
 reserved_microusd bigint NOT NULL DEFAULT 0 CHECK(reserved_microusd>=0),
 model_allowlist text[] NOT NULL DEFAULT '{}', note text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(organization_id,user_id),
 FOREIGN KEY(organization_id,user_id) REFERENCES users(organization_id,id)
);
CREATE UNIQUE INDEX organization_one_admin ON organization_members(organization_id) WHERE role='admin';
CREATE TABLE organization_ledger (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), organization_id uuid NOT NULL REFERENCES organizations(id),
 user_id uuid REFERENCES users(id), request_id uuid REFERENCES requests(id),
 amount_microusd bigint NOT NULL, balance_after_microusd bigint NOT NULL,
 kind text NOT NULL, note text NOT NULL DEFAULT '', created_by uuid REFERENCES users(id),
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE organization_audit (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), organization_id uuid NOT NULL REFERENCES organizations(id),
 actor_id uuid NOT NULL REFERENCES users(id), action text NOT NULL, target_id text NOT NULL,
 metadata jsonb NOT NULL DEFAULT '{}', created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE invitations ADD COLUMN organization_id uuid REFERENCES organizations(id);
ALTER TABLE invitations ADD COLUMN revoked_at timestamptz;
ALTER TABLE api_keys ADD COLUMN organization_id uuid REFERENCES organizations(id);
ALTER TABLE requests ADD COLUMN organization_id uuid REFERENCES organizations(id);
ALTER TABLE api_call_logs ADD COLUMN organization_id uuid REFERENCES organizations(id);
CREATE INDEX organization_requests_history ON requests(organization_id,created_at DESC,id DESC) WHERE organization_id IS NOT NULL;
CREATE INDEX organization_logs_history ON api_call_logs(organization_id,created_at DESC,id DESC) WHERE organization_id IS NOT NULL;
CREATE INDEX organization_ledger_history ON organization_ledger(organization_id,created_at DESC,id DESC);
CREATE INDEX organization_audit_history ON organization_audit(organization_id,created_at DESC,id DESC);
CREATE INDEX organization_invitations ON invitations(organization_id,created_at DESC) WHERE organization_id IS NOT NULL;

-- Corporate identity and billing ownership are immutable. No existing personal
-- user/key/request is assigned to an organization by this migration.
CREATE FUNCTION relay_organization_identity() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE expected uuid;
BEGIN
 IF TG_OP='UPDATE' THEN
  IF NEW.organization_id IS DISTINCT FROM OLD.organization_id THEN RAISE EXCEPTION 'organization ownership is immutable'; END IF;
  RETURN NEW;
 END IF;
 IF TG_TABLE_NAME='api_keys' THEN SELECT organization_id INTO expected FROM users WHERE id=NEW.user_id;
 ELSIF TG_TABLE_NAME='requests' THEN SELECT organization_id INTO expected FROM api_keys WHERE id=NEW.api_key_id AND user_id=NEW.user_id;
 ELSIF TG_TABLE_NAME='api_call_logs' THEN
  SELECT organization_id INTO expected FROM requests WHERE id=NEW.request_id;
  IF expected IS NULL THEN SELECT organization_id INTO expected FROM api_keys WHERE id=NEW.api_key_id; END IF;
 END IF;
 IF NEW.organization_id IS NOT NULL AND NEW.organization_id IS DISTINCT FROM expected THEN RAISE EXCEPTION 'organization mismatch'; END IF;
 NEW.organization_id=expected;
 RETURN NEW;
END $$;
CREATE TRIGGER user_organization_immutable BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION relay_organization_identity();
CREATE TRIGGER key_organization_identity BEFORE INSERT OR UPDATE ON api_keys FOR EACH ROW EXECUTE FUNCTION relay_organization_identity();
CREATE TRIGGER request_organization_identity BEFORE INSERT OR UPDATE ON requests FOR EACH ROW EXECUTE FUNCTION relay_organization_identity();
CREATE TRIGGER log_organization_identity BEFORE INSERT OR UPDATE ON api_call_logs FOR EACH ROW EXECUTE FUNCTION relay_organization_identity();

-- Tenant methods set transaction-local scope; never connection/session-wide.
ALTER TABLE organizations ENABLE ROW LEVEL SECURITY;
ALTER TABLE organizations FORCE ROW LEVEL SECURITY;
CREATE POLICY organization_scope ON organizations USING(current_setting('relay.platform_scope',true)='on' OR id::text=current_setting('relay.organization_id',true)) WITH CHECK(current_setting('relay.platform_scope',true)='on' OR id::text=current_setting('relay.organization_id',true));
DO $$ DECLARE table_name text; BEGIN
 FOREACH table_name IN ARRAY ARRAY['organization_members','organization_ledger','organization_audit'] LOOP
  EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',table_name);
  EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',table_name);
  EXECUTE format('CREATE POLICY tenant_scope ON %I USING(current_setting(''relay.platform_scope'',true)=''on'' OR organization_id::text=current_setting(''relay.organization_id'',true)) WITH CHECK(current_setting(''relay.platform_scope'',true)=''on'' OR organization_id::text=current_setting(''relay.organization_id'',true))',table_name);
 END LOOP;
END $$;
