-- +goose Up
-- Finding a role's bindings, to refuse deleting a role still in use and for
-- the role foreign key check on delete, without scanning every binding.
CREATE INDEX bindings_role ON bindings (role_id);

-- +goose Down
DROP INDEX bindings_role;
