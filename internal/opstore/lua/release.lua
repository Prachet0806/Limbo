local operation = redis.call('HMGET', KEYS[1], 'state', 'version', 'job_id', 'deadline_ms')
if operation[1] ~= 'UNKNOWN' or operation[2] ~= ARGV[2] or operation[3] ~= ARGV[3] then return 0 end
local clock = redis.call('TIME')
local now = clock[1] * 1000 + math.floor(clock[2] / 1000)
local due = math.min(tonumber(operation[4]), now + tonumber(ARGV[4]))
redis.call('HDEL', KEYS[1], 'job_id')
redis.call('HSET', KEYS[1], 'due_ms', due)
redis.call('ZADD', KEYS[2], due, ARGV[1])
return 1
