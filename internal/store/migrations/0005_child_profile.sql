-- 0005_child_profile.sql — child profile attributes needed for guideline-based
-- growth assessment (WHO z-scores require sex), plus history fields the plan
-- reserves. All nullable: NULL means "not recorded", never a guess.
ALTER TABLE baby ADD COLUMN sex TEXT CHECK (sex IS NULL OR sex IN ('male','female','unknown'));
ALTER TABLE baby ADD COLUMN blood_type TEXT;
ALTER TABLE baby ADD COLUMN birth_place TEXT;
ALTER TABLE baby ADD COLUMN birth_history TEXT;
ALTER TABLE baby ADD COLUMN medical_history TEXT;
ALTER TABLE baby ADD COLUMN family_history TEXT;
ALTER TABLE baby ADD COLUMN notes TEXT;
