local operation = redis.call('HMGET', KEYS[1], 'state', 'version', 'due_ms', 'job_id')
if operation[1] ~= 'UNKNOWN' or operation[2] ~= ARGV[2] or operation[4] then return 0 end
redis.call('ZADD', KEYS[2], operation[3], ARGV[1])
return 1
