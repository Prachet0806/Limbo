local existing = redis.call('GET', KEYS[1])
if existing then
    local old = ARGV[1] .. 'op:' .. existing
    local hash = redis.call('HGET', old, 'request_hash')
    if hash then
        if hash ~= ARGV[5] then return {'mismatch', existing} end
        local oldState = redis.call('HMGET', old, 'state', 'reason', 'ledger')
        if oldState[3] and redis.call('EXISTS', oldState[3]) == 1
            and not (oldState[1] == 'FAILED' and oldState[2] == 'not_applied') then
            redis.call('HINCRBY', oldState[3], 'dedupe_hits', 1)
        end
        return {'existing', existing}
    end
    redis.call('DEL', KEYS[1])
end

local clock = redis.call('TIME')
local now = clock[1] * 1000 + math.floor(clock[2] / 1000)
local lease = now + tonumber(ARGV[6])
local hour = math.floor(now / 3600000)
local ledger = ARGV[1] .. 'ledger:' .. ARGV[3] .. ':' .. hour
redis.call('HINCRBY', ledger, 'created', 1)
redis.call('HINCRBY', ledger, 'non_terminal', 1)
redis.call('EXPIRE', ledger, 2592000)
redis.call('SADD', KEYS[8], ARGV[3])
redis.call('HSET', KEYS[2], 'id', ARGV[2], 'route', ARGV[3], 'key', ARGV[4],
    'request_hash', ARGV[5], 'binding', KEYS[1], 'state', 'INFLIGHT',
    'attempt', 1, 'version', 1, 'created_ms', now, 'lease_ms', lease, 'owner', ARGV[9],
    'ledger', ledger, 'bucket', 'non_terminal')
if tonumber(ARGV[8]) > 0 then redis.call('PSETEX', KEYS[7], ARGV[8], ARGV[7]) end
redis.call('SET', KEYS[1], ARGV[2])
redis.call('ZADD', KEYS[3], lease, ARGV[2])
if redis.call('ZCARD', KEYS[4]) == 0 then
    redis.call('SET', KEYS[4] .. ':indexed', 'done')
end
redis.call('ZADD', KEYS[4], now, ARGV[2])
redis.call('ZADD', KEYS[4] .. ':state:INFLIGHT', now, ARGV[2])
local routeIndex = KEYS[4] .. ':route:' .. ARGV[3]
redis.call('ZADD', routeIndex, now, ARGV[2])
redis.call('ZADD', routeIndex .. ':INFLIGHT', now, ARGV[2])
redis.call('XADD', KEYS[5], 'MAXLEN', '~', 100000, '*', 'id', ARGV[2], 'from', 'NEW',
    'to', 'INFLIGHT', 'attempt', 1, 'version', 1, 'reason', 'begin', 'ts_ms', now)
redis.call('XADD', KEYS[6], '*', 'from', 'NEW', 'to', 'INFLIGHT',
    'attempt', 1, 'version', 1, 'reason', 'begin', 'ts_ms', now)
return {'created', ARGV[2], tostring(now), tostring(lease)}
