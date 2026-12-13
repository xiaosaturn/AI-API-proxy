-- Referral rewards never use historical/manual/bonus/reward credit as paid capital.
CREATE TABLE referral_settings (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 enabled boolean NOT NULL DEFAULT true,
 rate_ppm integer NOT NULL DEFAULT 50000 CHECK(rate_ppm BETWEEN 0 AND 500000),
 window_days integer NOT NULL DEFAULT 90 CHECK(window_days BETWEEN 1 AND 365),
 hold_days integer NOT NULL DEFAULT 7 CHECK(hold_days BETWEEN 0 AND 90),
 default_quota integer NOT NULL DEFAULT 5 CHECK(default_quota BETWEEN 1 AND 1000),
 exchange_cny_micros bigint NOT NULL DEFAULT 7500000 CHECK(exchange_cny_micros BETWEEN 100000 AND 100000000),
 min_reward_micros bigint NOT NULL DEFAULT 1000000 CHECK(min_reward_micros BETWEEN 10000 AND 1000000000)
);
INSERT INTO referral_settings(singleton) VALUES(true);
ALTER TABLE invitations ADD COLUMN referrer_user_id uuid REFERENCES users(id);
ALTER TABLE invitations ADD CONSTRAINT invitation_personal_scope CHECK(referrer_user_id IS NULL OR organization_id IS NULL);
CREATE UNIQUE INDEX referral_invitation_owner ON invitations(referrer_user_id) WHERE referrer_user_id IS NOT NULL;
CREATE TABLE referral_relations (
 referred_user_id uuid PRIMARY KEY REFERENCES users(id),
 referrer_user_id uuid NOT NULL REFERENCES users(id),
 invitation_id uuid NOT NULL REFERENCES invitations(id),
 rate_ppm integer NOT NULL CHECK(rate_ppm BETWEEN 0 AND 500000),
 hold_days integer NOT NULL CHECK(hold_days BETWEEN 0 AND 90),
 created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL,
 CHECK(referred_user_id<>referrer_user_id)
);
CREATE INDEX referral_relations_owner ON referral_relations(referrer_user_id,created_at DESC);
CREATE TABLE referral_recharges (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), user_id uuid NOT NULL REFERENCES users(id),
 payment_reference text NOT NULL UNIQUE CHECK(length(payment_reference) BETWEEN 1 AND 120),
 paid_cny_fen bigint NOT NULL CHECK(paid_cny_fen BETWEEN 1 AND 100000000),
 paid_microusd bigint NOT NULL CHECK(paid_microusd BETWEEN 1 AND 1000000000000),
 bonus_microusd bigint NOT NULL DEFAULT 0 CHECK(bonus_microusd BETWEEN 0 AND 1000000000000),
 note text NOT NULL DEFAULT '', created_by uuid NOT NULL REFERENCES users(id),
 created_at timestamptz NOT NULL DEFAULT now(), refunded_at timestamptz, refund_note text NOT NULL DEFAULT ''
);
CREATE INDEX referral_recharges_user ON referral_recharges(user_id,created_at DESC);
ALTER TABLE wallet_accounts ADD COLUMN referral_funding_initialized boolean NOT NULL DEFAULT false;
CREATE TABLE wallet_funding_lots (
 id bigserial PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id),
 source text NOT NULL CHECK(source IN ('legacy','adjustment','paid','bonus','reward')),
 recharge_id uuid REFERENCES referral_recharges(id),
 original_microusd bigint NOT NULL CHECK(original_microusd>0),
 remaining_microusd bigint NOT NULL CHECK(remaining_microusd>=0 AND remaining_microusd<=original_microusd),
 paid_cny_micros bigint NOT NULL DEFAULT 0 CHECK(paid_cny_micros>=0),
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX wallet_funding_available ON wallet_funding_lots(user_id,id) WHERE remaining_microusd>0;
CREATE INDEX wallet_funding_recharge ON wallet_funding_lots(recharge_id);
CREATE TABLE referral_exchanges (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), user_id uuid NOT NULL REFERENCES users(id),
 idempotency_key text NOT NULL CHECK(length(idempotency_key) BETWEEN 8 AND 100),
 reward_cny_micros bigint NOT NULL CHECK(reward_cny_micros>0),
 credit_microusd bigint NOT NULL CHECK(credit_microusd>0),
 exchange_cny_micros bigint NOT NULL CHECK(exchange_cny_micros>0),
 created_at timestamptz NOT NULL DEFAULT now(), UNIQUE(user_id,idempotency_key)
);
CREATE TABLE referral_commissions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), request_id uuid NOT NULL UNIQUE REFERENCES requests(id),
 referrer_user_id uuid NOT NULL REFERENCES users(id), referred_user_id uuid NOT NULL REFERENCES users(id),
 paid_cny_micros bigint NOT NULL CHECK(paid_cny_micros>0),
 reward_cny_micros bigint NOT NULL CHECK(reward_cny_micros>0), rate_ppm integer NOT NULL,
 available_at timestamptz NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 exchange_id uuid REFERENCES referral_exchanges(id), revoked_at timestamptz, revoke_note text NOT NULL DEFAULT '',
 CHECK(exchange_id IS NULL OR revoked_at IS NULL)
);
CREATE INDEX referral_commissions_owner ON referral_commissions(referrer_user_id,created_at DESC);
CREATE TABLE referral_consumptions (
 request_id uuid NOT NULL REFERENCES requests(id), lot_id bigint NOT NULL REFERENCES wallet_funding_lots(id),
 amount_microusd bigint NOT NULL CHECK(amount_microusd>0), paid_cny_micros bigint NOT NULL CHECK(paid_cny_micros>=0),
 PRIMARY KEY(request_id,lot_id)
);

-- Caller must hold wallet row lock. Lazy initialization includes held ordinary
-- requests, but excludes prepaid image keys and shared organization wallets.
CREATE FUNCTION referral_ensure_funding(uid uuid) RETURNS void LANGUAGE plpgsql AS $$
DECLARE initialized boolean; total bigint;
BEGIN
 SELECT referral_funding_initialized,balance_microusd INTO STRICT initialized,total FROM wallet_accounts WHERE user_id=uid FOR UPDATE;
 IF initialized THEN RETURN; END IF;
 SELECT total+COALESCE(sum(r.reserved_microusd),0) INTO total FROM requests r
 WHERE r.user_id=uid AND r.organization_id IS NULL AND r.status IN ('reserved','reconcile')
 AND NOT EXISTS(SELECT 1 FROM single_use_image_keys k WHERE k.api_key_id=r.api_key_id);
 IF total>0 THEN INSERT INTO wallet_funding_lots(user_id,source,original_microusd,remaining_microusd) VALUES(uid,'legacy',total,total); END IF;
 UPDATE wallet_accounts SET referral_funding_initialized=true WHERE user_id=uid;
END $$;

-- Funding is consumed in FIFO order at settlement, never at reservation.
-- A NULL request is an admin debit, which cannot produce commission.
CREATE FUNCTION referral_consume_funding(uid uuid, rid uuid, cost bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE lot record; rel record; remaining bigint:=cost; taken bigint; paid bigint; basis bigint:=0; reward bigint;
BEGIN
 IF cost<0 THEN RAISE EXCEPTION 'negative funding consumption'; END IF;
 PERFORM referral_ensure_funding(uid);
 FOR lot IN SELECT * FROM wallet_funding_lots WHERE user_id=uid AND remaining_microusd>0 ORDER BY id FOR UPDATE LOOP
   EXIT WHEN remaining=0;
   taken:=least(remaining,lot.remaining_microusd);
   -- Cumulative rounding conserves even very small fractions of real payment.
   paid:=floor(lot.paid_cny_micros::numeric*(lot.original_microusd-lot.remaining_microusd+taken)/lot.original_microusd)
         -floor(lot.paid_cny_micros::numeric*(lot.original_microusd-lot.remaining_microusd)/lot.original_microusd);
   UPDATE wallet_funding_lots SET remaining_microusd=remaining_microusd-taken WHERE id=lot.id;
   IF rid IS NOT NULL THEN INSERT INTO referral_consumptions VALUES(rid,lot.id,taken,paid); END IF;
   basis:=basis+paid; remaining:=remaining-taken;
 END LOOP;
 IF remaining<>0 THEN RAISE EXCEPTION 'wallet funding invariant violated'; END IF;
 IF rid IS NULL OR basis=0 THEN RETURN; END IF;
 SELECT rr.* INTO rel FROM referral_relations rr JOIN requests r ON r.id=rid
 JOIN users u ON u.id=rr.referrer_user_id JOIN users child ON child.id=rr.referred_user_id
 WHERE rr.referred_user_id=uid AND r.user_id=uid AND r.created_at>=rr.created_at AND r.created_at<rr.expires_at
 AND u.status='active' AND u.role='user' AND u.organization_id IS NULL
 AND child.organization_id IS NULL AND child.role='user'
 AND EXISTS(SELECT 1 FROM invitations i WHERE i.id=rr.invitation_id AND i.revoked_at IS NULL)
 AND (SELECT enabled FROM referral_settings WHERE singleton);
 IF NOT FOUND THEN RETURN; END IF;
 reward:=floor(basis::numeric*rel.rate_ppm/1000000);
 IF reward>0 THEN INSERT INTO referral_commissions(request_id,referrer_user_id,referred_user_id,paid_cny_micros,reward_cny_micros,rate_ppm,available_at)
 VALUES(rid,rel.referrer_user_id,uid,basis,reward,rel.rate_ppm,now()+make_interval(days=>rel.hold_days)); END IF;
END $$;
