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

-- 2026-12: employment type per member, and pension scheme for pensioners
-- (requested by the GN office for Advanced search).
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:government','employment_type','government','Government service','රජයේ සේවය','அரச சேவை',0);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:semi_government','employment_type','semi_government','Semi-government / state corporation','අර්ධ රාජ්‍ය / රාජ්‍ය සංස්ථා','அரை அரச / அரச கூட்டுத்தாபனம்',1);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:private','employment_type','private','Private sector','පෞද්ගලික අංශය','தனியார் துறை',2);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:self_employed','employment_type','self_employed','Self-employed','ස්වයං රැකියා','சுயதொழில்',3);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:business','employment_type','business','Business','ව්‍යාපාර','வியாபாரம்',4);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:agriculture','employment_type','agriculture','Farming / fishing','ගොවිතැන / ධීවර','விவசாயம் / மீன்பிடி',5);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:daily_wage','employment_type','daily_wage','Daily wage / casual labour','දෛනික වැටුප් / අනියම් කම්කරු','நாட்கூலி / தற்காலிகத் தொழில்',6);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:foreign','employment_type','foreign','Foreign employment','විදේශ රැකියා','வெளிநாட்டு வேலைவாய்ப்பு',7);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:pensioner','employment_type','pensioner','Pensioner','විශ්‍රාම වැටුප් ලාභී','ஓய்வூதியர்',8);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:unemployed','employment_type','unemployed','Unemployed','රැකියා විරහිත','வேலையற்றவர்',9);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:student','employment_type','student','Student','ශිෂ්‍ය','மாணவர்',10);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:household_duties','employment_type','household_duties','Household duties','ගෘහ කටයුතු','வீட்டுப் பணி',11);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:unable','employment_type','unable','Unable to work (illness / disability)','රෝග / ආබාධ නිසා රැකියා කළ නොහැකි','நோய் / இயலாமையால் வேலை செய்ய முடியாதவர்',12);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('employment_type:other','employment_type','other','Other','වෙනත්','வேறு',13);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('pension_scheme:public_service','pension_scheme','public_service','Public service pension (Dept. of Pensions)','රාජ්‍ය සේවා විශ්‍රාම වැටුප (විශ්‍රාම වැටුප් දෙපාර්තමේන්තුව)','அரச சேவை ஓய்வூதியம் (ஓய்வூதியத் திணைக்களம்)',0);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('pension_scheme:wop','pension_scheme','wop','Widows'' / orphans'' pension (W&OP)','වැන්දඹු හා අනත්දරු විශ්‍රාම වැටුප','விதவைகள் மற்றும் அநாதைகள் ஓய்வூதியம்',1);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('pension_scheme:farmers','pension_scheme','farmers','Farmers'' pension','ගොවි විශ්‍රාම වැටුප','விவசாயிகள் ஓய்வூதியம்',2);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('pension_scheme:fishermen','pension_scheme','fishermen','Fishermen''s pension','ධීවර විශ්‍රාම වැටුප','மீனவர் ஓய்வூதியம்',3);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('pension_scheme:self_employed','pension_scheme','self_employed','Self-employed persons'' pension','ස්වයං රැකියාලාභී විශ්‍රාම වැටුප','சுயதொழிலாளர் ஓய்வூதியம்',4);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('pension_scheme:other','pension_scheme','other','Other pension','වෙනත් විශ්‍රාම වැටුප','வேறு ஓய்வூதியம்',5);

-- 2026-12: document types for Document reports (the register of certificates
-- and applications the GN officer issues or certifies).
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('document_type:character_certificate','document_type','character_certificate','Character certificate','චරිත සහතිකය','நன்னடத்தைச் சான்றிதழ்',0);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('document_type:residence_certificate','document_type','residence_certificate','Residence certificate','පදිංචිය පිළිබඳ සහතිකය','வதிவிடச் சான்றிதழ்',1);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('document_type:nic_application','document_type','nic_application','National identity card application','ජාතික හැඳුනුම්පත් අයදුම්පත','தேசிய அடையாள அட்டை விண்ணப்பம்',2);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('document_type:income_certificate','document_type','income_certificate','Income certificate','ආදායම් සහතිකය','வருமானச் சான்றிதழ்',3);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('document_type:senior_citizen_id','document_type','senior_citizen_id','Senior citizen ID application','ජ්‍යෙෂ්ඨ පුරවැසි හැඳුනුම්පත් අයදුම්පත','முதியோர் அடையாள அட்டை விண்ணப்பம்',4);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('document_type:livestock_transport','document_type','livestock_transport','Livestock transport permit','සත්ව ප්‍රවාහන බලපත්‍රය','கால்நடை போக்குவரத்து அனுமதிப்பத்திரம்',5);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('document_type:timber_permit','document_type','timber_permit','Tree felling / timber transport recommendation','ගස් කැපීමේ / දැව ප්‍රවාහන නිර්දේශය','மரம் வெட்டுதல் / மரப் போக்குவரத்துப் பரிந்துரை',6);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('document_type:birth_death_report','document_type','birth_death_report','Late birth / death registration report','ප්‍රමාද උප්පැන්න / මරණ ලියාපදිංචි වාර්තාව','தாமதப் பிறப்பு / இறப்புப் பதிவு அறிக்கை',7);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('document_type:other','document_type','other','Other','වෙනත්','வேறு',8);

-- 2026-12: why a person is no longer a resident (deaths and departures).
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('exit_reason:deceased','exit_reason','deceased','Deceased','මියගොස් ඇත','இறந்துவிட்டார்',0);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('exit_reason:moved_out','exit_reason','moved_out','Moved out of the GN division','වසමෙන් පිටතට පදිංචිය වෙනස් කළ','கிராம அலுவலர் பிரிவை விட்டு வெளியேறினார்',1);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('exit_reason:moved_abroad','exit_reason','moved_abroad','Moved abroad permanently','ස්ථිරව විදේශගත වූ','நிரந்தரமாக வெளிநாடு சென்றார்',2);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('exit_reason:institution','exit_reason','institution','Moved to a care home or other institution','රැකවරණ නිවාසයකට හෝ වෙනත් ආයතනයකට ගිය','பராமரிப்பு இல்லம் அல்லது வேறு நிறுவனத்திற்குச் சென்றார்',3);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('exit_reason:missing','exit_reason','missing','Missing person','අතුරුදහන් වූ','காணாமல் போனவர்',4);
INSERT OR IGNORE INTO lookup_option(id,category,code,name_en,name_si,name_ta,sort_order) VALUES('exit_reason:other','exit_reason','other','Other reason','වෙනත් හේතුවක්','வேறு காரணம்',5);
