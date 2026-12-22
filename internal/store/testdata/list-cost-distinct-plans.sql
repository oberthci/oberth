-- Keep the 111 entries and fixed-width names; vary only an unrelated name per repository.
UPDATE runs SET admission=json_set(admission,'$.plan.entries[110].name',printf('test %03d',500+repo_id));
