create table web_session (
  id           integer primary key,
  actor_id     text not null references actor(id),
  session_hash text not null unique,
  label        text not null default '',
  created_at   text not null,
  expires_at   text not null,
  last_used_at text,
  revoked_at   text
);
create index web_session_actor on web_session(actor_id);

create table webauthn_credential (
  id             integer primary key,
  actor_id       text not null references actor(id),
  credential_id  text not null unique,
  alg            integer not null,
  public_key_der blob not null,
  sign_count     integer not null default 0,
  transports     text not null default '',
  name           text not null default '',
  created_at     text not null,
  last_used_at   text,
  revoked_at     text
);
create index webauthn_credential_actor on webauthn_credential(actor_id);

create table auth_link (
  id         integer primary key,
  actor_id   text not null references actor(id),
  code_hash  text not null unique,
  kind       text not null check (kind in ('setup', 'invite', 'login')),
  created_by text not null references actor(id),
  created_at text not null,
  expires_at text not null,
  used_at    text,
  revoked_at text
);
create index auth_link_actor on auth_link(actor_id);
