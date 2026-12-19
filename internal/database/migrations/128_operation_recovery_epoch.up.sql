-- Existing admissions are observed now, not attributed to an invented
-- historical epoch. A later whole-instance restore rotates session_instance.
CREATE FUNCTION operation_observation_epoch() RETURNS uuid
LANGUAGE sql STABLE AS $$ SELECT epoch FROM session_instance WHERE singleton $$;

ALTER TABLE operation_admissions ADD COLUMN observed_epoch uuid
 NOT NULL DEFAULT operation_observation_epoch();
