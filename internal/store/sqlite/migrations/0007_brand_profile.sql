-- Brand creative/channel profile (niche, audience, tone, languages, topics, notes),
-- owned by antro and read by antro-studio when connected.
ALTER TABLE brand ADD COLUMN profile_json TEXT NOT NULL DEFAULT '{}';
