-- +goose Up
UPDATE roles SET description = 'Every action on every kind'
WHERE id = '00000000-0000-0000-0000-000000000001';

-- +goose Down
UPDATE roles SET description = 'Every action on every kind, including latchkey.* kinds'
WHERE id = '00000000-0000-0000-0000-000000000001';
