-- Email не должен различаться регистром: вход по Runner@example.com и
-- runner@example.com обращается к одному аккаунту.
ALTER TABLE users DROP CONSTRAINT users_email_key;
CREATE UNIQUE INDEX uq_users_email_lower ON users (lower(email));
