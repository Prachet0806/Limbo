local current = redis.call('HMGET', KEYS[1], 'state', 'attempt', 'version', 'binding',
    'reason', 'ledger', 'bucket', 'unknown_since_ms', 'deadline_ms', 'lease_ms', 'route', 'created_ms')
if current[1] ~= ARGV[2] or current[2] ~= ARGV[3] or current[3] ~= ARGV[4] then
    return 0
end

local clock = redis.call('TIME')
local now = clock[1] * 1000 + math.floor(clock[2] / 1000)
local version = tonumber(current[3]) + 1
local to = ARGV[5]
local attempt = tonumber(current[2])
local lease = 0
local options = cjson.decode(ARGV[10])
if options.expired_lease and (current[1] ~= 'INFLIGHT' or tonumber(current[10]) > now) then
    return 0
end
if to == 'INFLIGHT' then
    if current[1] == 'FAILED' and current[5] ~= 'not_applied' then return 0 end
    if current[1] == 'UNKNOWN' then
        if not options.replay_kind or options.replay_kind == '' then return 0 end
        if tonumber(current[9]) <= now then return -1 end
    end
    attempt = attempt + 1
    lease = now + options.lease_ms
end
redis.call('HSET', KEYS[1], 'state', to, 'version', version, 'reason', ARGV[6],
    'resolved_by', ARGV[7], 'response', ARGV[8], 'updated_ms', now, 'lease_ms', lease, 'attempt', attempt)
redis.call('HDEL', KEYS[1], 'job_id')
redis.call('ZREM', KEYS[2], ARGV[1])
redis.call('ZREM', KEYS[6], ARGV[1])
local routeIndex = KEYS[9] .. ':route:' .. current[11]
local expiryMember = current[11] .. ':' .. ARGV[1]
if current[1] ~= to then
    redis.call('ZREM', KEYS[9] .. ':state:' .. current[1], ARGV[1])
    redis.call('ZREM', routeIndex .. ':' .. current[1], ARGV[1])
    redis.call('ZADD', KEYS[9] .. ':state:' .. to, current[12], ARGV[1])
    redis.call('ZADD', routeIndex .. ':' .. to, current[12], ARGV[1])
end
local bucket = 'non_terminal'
if to == 'UNKNOWN' then
    redis.call('HDEL', KEYS[1], 'owner')
    local since = tonumber(current[8]) or now
    local deadline = tonumber(current[9]) or (since + options.max_age_ms)
    redis.call('HSET', KEYS[1], 'unknown_since_ms', since, 'deadline_ms', deadline,
        'due_ms', math.min(deadline, now + options.delay_ms))
    redis.call('SADD', KEYS[3], ARGV[1])
elseif to == 'INFLIGHT' then
    redis.call('ZREM', KEYS[9] .. ':expiry', expiryMember)
    redis.call('HSET', KEYS[1], 'owner', options.owner)
    redis.call('SREM', KEYS[3], ARGV[1])
    redis.call('PERSIST', KEYS[1])
    redis.call('PERSIST', current[4])
    redis.call('PERSIST', KEYS[5])
    redis.call('ZADD', KEYS[2], lease, ARGV[1])
    if current[1] == 'FAILED' then
        redis.call('HDEL', KEYS[1], 'unknown_since_ms', 'deadline_ms', 'probes', 'absences', 'strategy', 'replays')
    end
    if options.replay_kind and options.replay_kind ~= '' then
        redis.call('HINCRBY', KEYS[1], 'replays', 1)
        if options.replay_kind == 'unsafe' and current[6] and redis.call('EXISTS', current[6]) == 1 then
            redis.call('HINCRBY', current[6], 'unsafe_replays', 1)
        end
    end
    if options.body_ttl_ms > 0 then redis.call('PSETEX', KEYS[7], options.body_ttl_ms, ARGV[11]) end
else
    redis.call('HDEL', KEYS[1], 'owner')
    if to == 'CONFIRMED' then
        bucket = 'confirmed_' .. ARGV[7]
    elseif to == 'FAILED' then
        if ARGV[6] == 'not_applied' then bucket = 'failed_not_applied'
        elseif ARGV[7] == 'manual' then bucket = 'failed_manual'
        else bucket = 'failed_definitive' end
    else
        bucket = 'unresolved'
        redis.call('XADD', KEYS[8], 'MAXLEN', '~', 10000, '*', 'id', ARGV[1], 'attempt', attempt,
            'version', version, 'reason', ARGV[6], 'ts_ms', now)
    end
    redis.call('SREM', KEYS[3], ARGV[1])
    -- UNRESOLVED still needs a decision, so retention starts when an operator makes one.
    if to ~= 'UNRESOLVED' then
        redis.call('PEXPIRE', KEYS[1], ARGV[9])
        redis.call('PEXPIRE', current[4], ARGV[9])
        redis.call('ZADD', KEYS[9] .. ':expiry', now + tonumber(ARGV[9]), expiryMember)
    end
    if options.notify and current[8] then
        redis.call('XADD', KEYS[4], 'MAXLEN', '~', 100000, '*', 'id', ARGV[1], 'route', current[11], 'state', to,
            'version', version, 'reason', ARGV[6], 'resolved_by', ARGV[7], 'ts_ms', now)
    end
    if options.recheck_ms then redis.call('ZADD', KEYS[10], now + options.recheck_ms, ARGV[1]) end
end
if options.progress then
    redis.call('HSET', KEYS[1], 'probes', options.progress.probes,
        'absences', options.progress.absences, 'strategy', options.progress.strategy)
end
if current[6] and current[7] and current[7] ~= bucket and redis.call('EXISTS', current[6]) == 1 then
    redis.call('HINCRBY', current[6], current[7], -1)
    redis.call('HINCRBY', current[6], bucket, 1)
    redis.call('HSET', KEYS[1], 'bucket', bucket)
end
redis.call('XADD', KEYS[5], '*', 'from', current[1], 'to', to, 'attempt', attempt,
    'version', version, 'reason', ARGV[6], 'ts_ms', now, 'resolved_by', ARGV[7],
    'actor', options.actor or '', 'note', options.note or '')
if to == 'CONFIRMED' or to == 'FAILED' then
    redis.call('PEXPIRE', KEYS[5], ARGV[9])
end
return version
