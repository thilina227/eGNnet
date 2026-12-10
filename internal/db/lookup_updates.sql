-- Lookup changes made after v0.1. Runs on every start (after seed.sql on a
-- fresh install), so every statement must be idempotent.

-- 2026-12: monthly income brackets above 50,000 (requested by the GN office).
-- The paper form's top box is "50000ට වැඩි" (above 50,000). New brackets cover
-- 50,001 up to 500,000 with a final "above 500,000". The old "above 50,000"
-- option is kept (households already point at it) but retired from the
-- data-entry dropdown and labelled as the old bracket. It keeps sort order 9 so
-- it sits between 35,001-50,000 and 50,001-75,000 in filters and reports.
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('income_bracket:50001_75000','income_bracket','50001_75000','50,001 - 75,000','50001-75000','50,001 - 75,000',10);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('income_bracket:75001_100000','income_bracket','75001_100000','75,001 - 100,000','75001-100000','75,001 - 100,000',11);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('income_bracket:100001_150000','income_bracket','100001_150000','100,001 - 150,000','100001-150000','100,001 - 150,000',12);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('income_bracket:150001_200000','income_bracket','150001_200000','150,001 - 200,000','150001-200000','150,001 - 200,000',13);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('income_bracket:200001_300000','income_bracket','200001_300000','200,001 - 300,000','200001-300000','200,001 - 300,000',14);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('income_bracket:300001_500000','income_bracket','300001_500000','300,001 - 500,000','300001-500000','300,001 - 500,000',15);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('income_bracket:gt_500000','income_bracket','gt_500000','Above 500,000','500000ට වැඩි','500,000 க்கு மேல்',16);
UPDATE lookup_option SET active=0,
  name_en='Above 50,000 (old bracket)',
  name_si='50000ට වැඩි (පැරණි පරාසය)',
  name_ta='50,000 க்கு மேல் (பழைய வரம்பு)'
  WHERE id='income_bracket:gt_50000';
