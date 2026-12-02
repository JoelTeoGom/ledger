-- Test accounts with money. The API cannot set a balance, so these rows are the only way to get one
-- before transfers exist. Balances add up to zero per currency, as if system:external had topped up
-- every wallet. There are no movements behind them yet, so a reconciler would flag them.

INSERT INTO accounts (id, name, currency, balance, allow_negative, status, created_at, updated_at) VALUES
    ('01938000-0000-7000-8000-000000000001', 'system:external', 'EUR', -150000, TRUE,  'active', now(), now()),
    ('01938000-0000-7000-8000-000000000002', 'wallet:alice',    'EUR',  100000, FALSE, 'active', now(), now()),
    ('01938000-0000-7000-8000-000000000003', 'wallet:bob',      'EUR',   50000, FALSE, 'active', now(), now()),
    ('01938000-0000-7000-8000-000000000004', 'merchant:coffee', 'EUR',       0, FALSE, 'active', now(), now()),
    ('01938000-0000-7000-8000-000000000005', 'wallet:closed',   'EUR',       0, FALSE, 'closed', now(), now()),
    ('01938000-0000-7000-8000-000000000006', 'system:external', 'GBP',  -20000, TRUE,  'active', now(), now()),
    ('01938000-0000-7000-8000-000000000007', 'wallet:carol',    'GBP',   20000, FALSE, 'active', now(), now())
ON CONFLICT (id) DO NOTHING;
