-- Fictional records for an empty tagged v0.5.7 installation only.
UPDATE company_settings SET timezone='UTC', next_invoice_number=81003;
INSERT INTO customers(company_id,display_name,status,deleted_at)
 SELECT id,'Moon Orchard '||n,'customer',CASE WHEN n=15 THEN now() END
 FROM companies CROSS JOIN generate_series(1,15) n ORDER BY n;
INSERT INTO customer_contacts(company_id,customer_id,first_name)
 SELECT company_id,id,'Contact '||id FROM customers WHERE id<=7;
INSERT INTO locations(company_id,object_type,object_id,title,is_primary)
 SELECT company_id,'customer',id,'Site '||n,n<=15
 FROM generate_series(1,22) n JOIN customers ON id=1+(n-1)%15 ORDER BY n;
INSERT INTO assets(company_id,customer_id,location_id,asset_type_id,name)
 SELECT company_id,id,CASE WHEN id=1 THEN id END,
 (SELECT id FROM asset_types WHERE name='Generator'),'Dynamo '||id
 FROM customers WHERE id<=3 ORDER BY customers.id;
-- Tagged 044 already keeps Planning and In Progress under project:in_progress.
INSERT INTO statuses(company_id,workflow_id,name,color,sort_order,category_key,category_order)
 SELECT s.company_id,s.workflow_id,v.label,s.color,10+v.ord,s.category_key,v.ord
 FROM statuses s JOIN (VALUES ('job:pending',2,'Awaiting parts'),
 ('job:pending',3,'Awaiting access'))
 v(category,ord,label) ON s.category_key=v.category WHERE s.is_category_default;
INSERT INTO jobs(company_id,customer_id,location_id,asset_id,job_type,status_id)
 SELECT c.company_id,c.id,c.id,CASE WHEN n<=2 THEN c.id END,'Inspection '||n,s.id
 FROM generate_series(1,27) n JOIN customers c ON c.id=1+(n-1)%14
 JOIN statuses s ON s.company_id=c.company_id AND s.category_key='job:pending'
 AND s.category_order=1+(n-1)%3 ORDER BY n;
INSERT INTO job_assignments(job_id,user_id)
 SELECT j.id,u.id FROM jobs j JOIN users u ON u.company_id=j.company_id
 WHERE u.id=4 OR (j.id<=3 AND u.id=2);
UPDATE jobs j SET assignments=(SELECT jsonb_agg(jsonb_build_object('user_id',u.id,'name',u.name) ORDER BY u.id)
 FROM job_assignments a JOIN users u ON u.id=a.user_id WHERE a.job_id=j.id);
INSERT INTO time_entries(company_id,user_id,job_id,clock_in,clock_out)
 SELECT company_id,4,id,'2023-01-01 09:00+00','2023-01-01 10:00+00' FROM jobs WHERE id=1;
INSERT INTO items(company_id,name,unit_price)
 SELECT id,'Service '||n,10*n FROM companies CROSS JOIN generate_series(1,5) n;
INSERT INTO invoices(company_id,customer_id,job_id,status_id,invoice_number,title,invoice_date,due_date,line_items,tax_rate)
 SELECT j.company_id,j.customer_id,j.id,s.id,81000+j.id,'Orchard service','2023-01-02','2023-02-01',
 (SELECT jsonb_agg(jsonb_build_object('title',name,'unit_price',unit_price,'quantity',1) ORDER BY items.id)
 FROM items WHERE id<=2+j.id),0
 FROM jobs j JOIN statuses s USING(company_id)
 WHERE j.id<=2 AND s.category_key='invoice:invoiced' AND s.is_category_default ORDER BY j.id;
