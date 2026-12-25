-- +goose Up
alter table competition_import_diff
    add column dismissed_at timestamptz;

-- +goose Down
delete from competition_import_diff where dismissed_at is not null;

alter table competition_import_diff
    drop column dismissed_at;
