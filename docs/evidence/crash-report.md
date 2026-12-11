# Limbo crash exploration

Finite seeded crash schedules supply recovery evidence for the tested fixtures.

| Seed | Schedule | Verified crashes | Result |
|---:|---|---:|---|
| 11 | probe_claimed_before_http → after_response_before_persist | 2/2 | pass |
| 11 | after_replay_before_persist → after_probe_enqueued | 2/2 | pass |
| 11 | after_response_before_persist → after_request_written | 2/2 | pass |
| 11 | after_confirmed_before_client_write → after_probe_enqueued | 2/2 | pass |
| 11 | after_absent_before_replay → after_probe_enqueued | 2/2 | pass |
| 11 | after_inflight_before_send → after_response_before_persist | 2/2 | pass |
| 11 | after_replay_before_persist@1 | 1/1 | pass |
| 11 | after_unknown_before_enqueue → after_confirmed_before_client_write | 2/2 | pass |
| 11 | after_request_written → after_request_written | 2/2 | pass |
| 11 | after_request_written@1 | 1/1 | pass |
| 11 | after_probe_enqueued → probe_claimed_before_http | 2/2 | pass |
| 11 | after_confirmed_before_client_write → after_unknown_before_enqueue | 2/2 | pass |
| 11 | probe_response_before_persist → after_response_before_persist | 2/2 | pass |
| 11 | after_probe_enqueued → after_op_created | 2/2 | pass |
| 11 | after_absent_before_replay@1 | 1/1 | pass |
| 11 | after_absent_before_replay → after_response_before_persist | 2/2 | pass |
| 11 | after_unknown_before_enqueue → after_inflight_before_send | 2/2 | pass |
| 11 | after_probe_enqueued@1 | 1/1 | pass |
| 11 | after_response_before_persist → after_inflight_before_send | 2/2 | pass |
| 11 | after_confirmed_before_client_write → after_response_before_persist | 2/2 | pass |
| 11 | probe_claimed_before_http → after_unknown_before_enqueue | 2/2 | pass |
| 11 | probe_claimed_before_http → after_op_created | 2/2 | pass |
| 11 | after_unknown_before_enqueue → after_response_before_persist | 2/2 | pass |
| 11 | after_probe_enqueued → after_request_written | 2/2 | pass |
| 11 | after_request_written → after_inflight_before_send | 2/2 | pass |
| 11 | probe_response_before_persist → after_inflight_before_send | 2/2 | pass |
| 11 | after_replay_before_persist@2 | 1/1 | pass |
| 11 | after_probe_enqueued → after_probe_enqueued | 2/2 | pass |
| 11 | after_op_created@1 | 1/1 | pass |
| 11 | after_response_before_persist → after_confirmed_before_client_write | 2/2 | pass |
| 11 | after_response_before_persist → after_probe_enqueued | 2/2 | pass |
| 11 | after_request_written → after_unknown_before_enqueue | 2/2 | pass |
| 11 | after_confirmed_before_client_write → after_request_written | 2/2 | pass |
| 11 | after_unknown_before_enqueue → after_replay_before_persist | 2/2 | pass |
| 11 | after_inflight_before_send → after_absent_before_replay | 2/2 | pass |
| 11 | probe_response_before_persist → probe_claimed_before_http | 2/2 | pass |
| 11 | after_confirmed_before_client_write@2 | 1/1 | pass |
| 11 | after_confirmed_before_client_write → probe_response_before_persist | 2/2 | pass |
| 11 | probe_response_before_persist → after_confirmed_before_client_write | 2/2 | pass |
| 11 | after_request_written → after_response_before_persist | 2/2 | pass |
| 11 | after_op_created → after_probe_enqueued | 2/2 | pass |
| 11 | after_request_written → after_absent_before_replay | 2/2 | pass |
| 11 | after_absent_before_replay → probe_response_before_persist | 2/2 | pass |
| 11 | after_request_written → after_replay_before_persist | 2/2 | pass |
| 11 | after_unknown_before_enqueue → after_absent_before_replay | 2/2 | pass |
| 11 | after_probe_enqueued → probe_response_before_persist | 2/2 | pass |
| 11 | probe_claimed_before_http → after_probe_enqueued | 2/2 | pass |
| 11 | after_inflight_before_send → after_probe_enqueued | 2/2 | pass |
| 11 | after_replay_before_persist → after_inflight_before_send | 2/2 | pass |
| 11 | after_op_created → after_confirmed_before_client_write | 2/2 | pass |
| 11 | after_op_created → after_unknown_before_enqueue | 2/2 | pass |
| 11 | after_absent_before_replay → after_inflight_before_send | 2/2 | pass |
| 11 | after_response_before_persist@2 | 1/1 | pass |
| 11 | after_probe_enqueued → after_replay_before_persist | 2/2 | pass |
| 11 | after_op_created → after_inflight_before_send | 2/2 | pass |
| 11 | after_probe_enqueued → after_confirmed_before_client_write | 2/2 | pass |
| 11 | after_inflight_before_send → probe_response_before_persist | 2/2 | pass |
| 11 | probe_claimed_before_http → after_inflight_before_send | 2/2 | pass |
| 11 | after_request_written → probe_claimed_before_http | 2/2 | pass |
| 11 | after_inflight_before_send@2 | 1/1 | pass |
| 11 | after_unknown_before_enqueue@2 | 1/1 | pass |
| 11 | after_unknown_before_enqueue → probe_claimed_before_http | 2/2 | pass |
| 11 | after_response_before_persist → after_response_before_persist | 2/2 | pass |
| 11 | after_inflight_before_send@1 | 1/1 | pass |
| 11 | probe_claimed_before_http → probe_claimed_before_http | 2/2 | pass |
| 11 | after_replay_before_persist → probe_claimed_before_http | 2/2 | pass |
| 11 | after_unknown_before_enqueue → probe_response_before_persist | 2/2 | pass |
| 11 | probe_response_before_persist → after_unknown_before_enqueue | 2/2 | pass |
| 11 | after_op_created@2 | 1/1 | pass |
| 11 | after_response_before_persist → after_unknown_before_enqueue | 2/2 | pass |
| 11 | after_inflight_before_send → after_op_created | 2/2 | pass |
| 11 | probe_claimed_before_http → after_request_written | 2/2 | pass |
| 11 | probe_response_before_persist → probe_response_before_persist | 2/2 | pass |
| 11 | probe_claimed_before_http → probe_response_before_persist | 2/2 | pass |
| 11 | after_confirmed_before_client_write → after_inflight_before_send | 2/2 | pass |
| 11 | after_probe_enqueued → after_unknown_before_enqueue | 2/2 | pass |
| 11 | after_response_before_persist → after_absent_before_replay | 2/2 | pass |
| 11 | probe_claimed_before_http → after_absent_before_replay | 2/2 | pass |
| 11 | after_request_written@2 | 1/1 | pass |
| 11 | probe_response_before_persist@2 | 1/1 | pass |
| 11 | after_response_before_persist → after_op_created | 2/2 | pass |
| 11 | after_op_created → probe_response_before_persist | 2/2 | pass |
| 11 | after_unknown_before_enqueue@1 | 1/1 | pass |
| 11 | after_inflight_before_send → after_replay_before_persist | 2/2 | pass |
| 11 | after_response_before_persist → after_replay_before_persist | 2/2 | pass |
| 11 | after_inflight_before_send → after_request_written | 2/2 | pass |
| 11 | after_probe_enqueued → after_absent_before_replay | 2/2 | pass |
| 11 | probe_response_before_persist → after_absent_before_replay | 2/2 | pass |
| 11 | probe_claimed_before_http@2 | 1/1 | pass |
| 11 | after_confirmed_before_client_write → after_absent_before_replay | 2/2 | pass |
| 11 | probe_claimed_before_http → after_confirmed_before_client_write | 2/2 | pass |
| 11 | after_probe_enqueued → after_response_before_persist | 2/2 | pass |
| 11 | after_absent_before_replay → after_confirmed_before_client_write | 2/2 | pass |
| 11 | after_unknown_before_enqueue → after_op_created | 2/2 | pass |
| 11 | after_replay_before_persist → after_absent_before_replay | 2/2 | pass |
| 11 | after_inflight_before_send → after_unknown_before_enqueue | 2/2 | pass |
| 11 | after_op_created → after_absent_before_replay | 2/2 | pass |
| 11 | after_absent_before_replay@2 | 1/1 | pass |
| 11 | after_absent_before_replay → probe_claimed_before_http | 2/2 | pass |
| 11 | after_op_created → after_request_written | 2/2 | pass |
| 11 | after_probe_enqueued → after_inflight_before_send | 2/2 | pass |
| 11 | after_inflight_before_send → probe_claimed_before_http | 2/2 | pass |
| 11 | after_request_written → after_probe_enqueued | 2/2 | pass |
| 11 | after_inflight_before_send → after_inflight_before_send | 2/2 | pass |
| 11 | after_absent_before_replay → after_absent_before_replay | 2/2 | pass |
| 11 | after_request_written → probe_response_before_persist | 2/2 | pass |
| 11 | after_absent_before_replay → after_unknown_before_enqueue | 2/2 | pass |
| 11 | after_op_created → after_op_created | 2/2 | pass |
| 11 | after_unknown_before_enqueue → after_request_written | 2/2 | pass |
| 11 | after_replay_before_persist → after_replay_before_persist | 2/2 | pass |
| 11 | after_confirmed_before_client_write → after_replay_before_persist | 2/2 | pass |
| 11 | after_replay_before_persist → after_unknown_before_enqueue | 2/2 | pass |
| 11 | probe_response_before_persist → after_replay_before_persist | 2/2 | pass |
| 11 | probe_response_before_persist → after_op_created | 2/2 | pass |
| 11 | after_unknown_before_enqueue → after_probe_enqueued | 2/2 | pass |
| 11 | after_absent_before_replay → after_replay_before_persist | 2/2 | pass |
| 11 | probe_response_before_persist → after_request_written | 2/2 | pass |
| 11 | probe_claimed_before_http → after_replay_before_persist | 2/2 | pass |
| 11 | after_confirmed_before_client_write → probe_claimed_before_http | 2/2 | pass |
| 11 | after_request_written → after_op_created | 2/2 | pass |
| 11 | after_unknown_before_enqueue → after_unknown_before_enqueue | 2/2 | pass |
| 11 | after_op_created → after_replay_before_persist | 2/2 | pass |
| 11 | after_response_before_persist → probe_response_before_persist | 2/2 | pass |
| 11 | probe_response_before_persist@1 | 1/1 | pass |
| 11 | after_replay_before_persist → after_response_before_persist | 2/2 | pass |
| 11 | after_replay_before_persist → probe_response_before_persist | 2/2 | pass |
| 11 | after_response_before_persist → probe_claimed_before_http | 2/2 | pass |
| 11 | after_replay_before_persist → after_op_created | 2/2 | pass |
| 11 | after_response_before_persist@1 | 1/1 | pass |
| 11 | after_replay_before_persist → after_confirmed_before_client_write | 2/2 | pass |
| 11 | after_op_created → after_response_before_persist | 2/2 | pass |
| 11 | after_inflight_before_send → after_confirmed_before_client_write | 2/2 | pass |
| 11 | after_replay_before_persist → after_request_written | 2/2 | pass |
| 11 | after_confirmed_before_client_write → after_confirmed_before_client_write | 2/2 | pass |
| 11 | after_confirmed_before_client_write → after_op_created | 2/2 | pass |
| 11 | after_probe_enqueued@2 | 1/1 | pass |
| 11 | probe_claimed_before_http@1 | 1/1 | pass |
| 11 | after_request_written → after_confirmed_before_client_write | 2/2 | pass |
| 11 | probe_response_before_persist → after_probe_enqueued | 2/2 | pass |
| 11 | after_absent_before_replay → after_op_created | 2/2 | pass |
| 11 | after_op_created → probe_claimed_before_http | 2/2 | pass |
| 11 | after_confirmed_before_client_write@1 | 1/1 | pass |
| 11 | after_absent_before_replay → after_request_written | 2/2 | pass |
| 22 | after_op_created → probe_claimed_before_http | 2/2 | pass |
| 22 | probe_claimed_before_http → probe_claimed_before_http | 2/2 | pass |
| 22 | after_probe_enqueued → probe_response_before_persist | 2/2 | pass |
| 22 | after_unknown_before_enqueue → after_absent_before_replay | 2/2 | pass |
| 22 | after_unknown_before_enqueue → after_op_created | 2/2 | pass |
| 22 | after_op_created → after_request_written | 2/2 | pass |
| 22 | after_replay_before_persist → after_inflight_before_send | 2/2 | pass |
| 22 | after_inflight_before_send → probe_response_before_persist | 2/2 | pass |
| 22 | after_probe_enqueued → after_probe_enqueued | 2/2 | pass |
| 22 | probe_response_before_persist → after_confirmed_before_client_write | 2/2 | pass |
| 22 | after_confirmed_before_client_write → probe_response_before_persist | 2/2 | pass |
| 22 | after_confirmed_before_client_write → after_op_created | 2/2 | pass |
| 22 | after_inflight_before_send → after_inflight_before_send | 2/2 | pass |
| 22 | after_inflight_before_send → probe_claimed_before_http | 2/2 | pass |
| 22 | after_replay_before_persist → after_unknown_before_enqueue | 2/2 | pass |
| 22 | after_replay_before_persist → after_response_before_persist | 2/2 | pass |
| 22 | after_request_written → after_response_before_persist | 2/2 | pass |
| 22 | after_request_written → after_replay_before_persist | 2/2 | pass |
| 22 | after_probe_enqueued → after_replay_before_persist | 2/2 | pass |
| 22 | after_absent_before_replay → after_inflight_before_send | 2/2 | pass |
| 22 | after_confirmed_before_client_write → after_request_written | 2/2 | pass |
| 22 | after_inflight_before_send → after_unknown_before_enqueue | 2/2 | pass |
| 22 | after_absent_before_replay → after_probe_enqueued | 2/2 | pass |
| 22 | after_unknown_before_enqueue → probe_claimed_before_http | 2/2 | pass |
| 22 | after_confirmed_before_client_write@1 | 1/1 | pass |
| 22 | probe_response_before_persist → after_request_written | 2/2 | pass |
| 22 | after_confirmed_before_client_write → after_response_before_persist | 2/2 | pass |
| 22 | probe_response_before_persist → after_op_created | 2/2 | pass |
| 22 | after_absent_before_replay@2 | 1/1 | pass |
| 22 | after_inflight_before_send → after_confirmed_before_client_write | 2/2 | pass |
| 22 | after_absent_before_replay → probe_claimed_before_http | 2/2 | pass |
| 22 | after_inflight_before_send → after_op_created | 2/2 | pass |
| 22 | probe_response_before_persist@2 | 1/1 | pass |
| 22 | after_replay_before_persist@1 | 1/1 | pass |
| 22 | after_absent_before_replay → after_absent_before_replay | 2/2 | pass |
| 22 | after_absent_before_replay → after_op_created | 2/2 | pass |
| 22 | after_request_written → after_confirmed_before_client_write | 2/2 | pass |
| 22 | after_response_before_persist → probe_response_before_persist | 2/2 | pass |
| 22 | after_replay_before_persist → after_probe_enqueued | 2/2 | pass |
| 22 | after_probe_enqueued@2 | 1/1 | pass |
| 22 | after_op_created → after_absent_before_replay | 2/2 | pass |
| 22 | after_absent_before_replay → after_confirmed_before_client_write | 2/2 | pass |
| 22 | after_inflight_before_send@1 | 1/1 | pass |
| 22 | after_replay_before_persist → probe_response_before_persist | 2/2 | pass |
| 22 | after_response_before_persist → probe_claimed_before_http | 2/2 | pass |
| 22 | after_probe_enqueued → after_inflight_before_send | 2/2 | pass |
| 22 | after_unknown_before_enqueue → after_inflight_before_send | 2/2 | pass |
| 22 | after_absent_before_replay@1 | 1/1 | pass |
| 22 | after_request_written → after_inflight_before_send | 2/2 | pass |
| 22 | after_request_written@1 | 1/1 | pass |
| 22 | after_request_written@2 | 1/1 | pass |
| 22 | after_probe_enqueued → after_absent_before_replay | 2/2 | pass |
| 22 | probe_response_before_persist → after_inflight_before_send | 2/2 | pass |
| 22 | probe_claimed_before_http → after_request_written | 2/2 | pass |
| 22 | after_confirmed_before_client_write → probe_claimed_before_http | 2/2 | pass |
| 22 | probe_response_before_persist → after_unknown_before_enqueue | 2/2 | pass |
| 22 | after_confirmed_before_client_write → after_replay_before_persist | 2/2 | pass |
| 22 | after_unknown_before_enqueue → after_probe_enqueued | 2/2 | pass |
| 22 | after_absent_before_replay → probe_response_before_persist | 2/2 | pass |
| 22 | after_response_before_persist → after_confirmed_before_client_write | 2/2 | pass |
| 22 | after_unknown_before_enqueue → after_response_before_persist | 2/2 | pass |
| 22 | after_request_written → after_request_written | 2/2 | pass |
| 22 | after_probe_enqueued → probe_claimed_before_http | 2/2 | pass |
| 22 | after_request_written → after_op_created | 2/2 | pass |
| 22 | after_response_before_persist → after_replay_before_persist | 2/2 | pass |
| 22 | after_response_before_persist@2 | 1/1 | pass |
| 22 | after_op_created → after_unknown_before_enqueue | 2/2 | pass |
| 22 | after_replay_before_persist → after_request_written | 2/2 | pass |
| 22 | after_op_created → probe_response_before_persist | 2/2 | pass |
| 22 | after_response_before_persist → after_op_created | 2/2 | pass |
| 22 | after_unknown_before_enqueue → probe_response_before_persist | 2/2 | pass |
| 22 | probe_claimed_before_http → after_probe_enqueued | 2/2 | pass |
| 22 | probe_claimed_before_http → after_absent_before_replay | 2/2 | pass |
| 22 | after_inflight_before_send → after_absent_before_replay | 2/2 | pass |
| 22 | probe_claimed_before_http → after_response_before_persist | 2/2 | pass |
| 22 | after_response_before_persist → after_inflight_before_send | 2/2 | pass |
| 22 | after_unknown_before_enqueue → after_confirmed_before_client_write | 2/2 | pass |
| 22 | probe_claimed_before_http → after_replay_before_persist | 2/2 | pass |
| 22 | probe_claimed_before_http → after_confirmed_before_client_write | 2/2 | pass |
| 22 | after_probe_enqueued@1 | 1/1 | pass |
| 22 | probe_claimed_before_http@2 | 1/1 | pass |
| 22 | after_op_created → after_confirmed_before_client_write | 2/2 | pass |
| 22 | after_confirmed_before_client_write → after_absent_before_replay | 2/2 | pass |
| 22 | after_absent_before_replay → after_response_before_persist | 2/2 | pass |
| 22 | probe_response_before_persist → probe_claimed_before_http | 2/2 | pass |
| 22 | after_probe_enqueued → after_response_before_persist | 2/2 | pass |
| 22 | probe_response_before_persist → probe_response_before_persist | 2/2 | pass |
| 22 | after_confirmed_before_client_write → after_inflight_before_send | 2/2 | pass |
| 22 | after_unknown_before_enqueue@2 | 1/1 | pass |
| 22 | after_unknown_before_enqueue → after_unknown_before_enqueue | 2/2 | pass |
| 22 | after_op_created@1 | 1/1 | pass |
| 22 | after_op_created → after_response_before_persist | 2/2 | pass |
| 22 | probe_response_before_persist → after_probe_enqueued | 2/2 | pass |
| 22 | after_op_created → after_replay_before_persist | 2/2 | pass |
| 22 | after_confirmed_before_client_write → after_probe_enqueued | 2/2 | pass |
| 22 | after_replay_before_persist → probe_claimed_before_http | 2/2 | pass |
| 22 | after_op_created → after_op_created | 2/2 | pass |
| 22 | after_op_created → after_inflight_before_send | 2/2 | pass |
| 22 | after_probe_enqueued → after_request_written | 2/2 | pass |
| 22 | probe_response_before_persist → after_replay_before_persist | 2/2 | pass |
| 22 | probe_claimed_before_http@1 | 1/1 | pass |
| 22 | after_op_created → after_probe_enqueued | 2/2 | pass |
| 22 | after_response_before_persist → after_unknown_before_enqueue | 2/2 | pass |
| 22 | after_inflight_before_send → after_replay_before_persist | 2/2 | pass |
| 22 | after_request_written → probe_claimed_before_http | 2/2 | pass |
| 22 | after_inflight_before_send → after_probe_enqueued | 2/2 | pass |
| 22 | after_request_written → after_absent_before_replay | 2/2 | pass |
| 22 | after_inflight_before_send → after_response_before_persist | 2/2 | pass |
| 22 | after_absent_before_replay → after_replay_before_persist | 2/2 | pass |
| 22 | after_request_written → probe_response_before_persist | 2/2 | pass |
| 22 | probe_response_before_persist → after_response_before_persist | 2/2 | pass |
| 22 | after_replay_before_persist → after_absent_before_replay | 2/2 | pass |
| 22 | after_inflight_before_send@2 | 1/1 | pass |
| 22 | after_probe_enqueued → after_op_created | 2/2 | pass |
| 22 | after_confirmed_before_client_write → after_unknown_before_enqueue | 2/2 | pass |
| 22 | after_probe_enqueued → after_unknown_before_enqueue | 2/2 | pass |
| 22 | after_unknown_before_enqueue → after_replay_before_persist | 2/2 | pass |
| 22 | after_absent_before_replay → after_unknown_before_enqueue | 2/2 | pass |
| 22 | after_inflight_before_send → after_request_written | 2/2 | pass |
| 22 | after_probe_enqueued → after_confirmed_before_client_write | 2/2 | pass |
| 22 | probe_claimed_before_http → after_unknown_before_enqueue | 2/2 | pass |
| 22 | after_replay_before_persist → after_replay_before_persist | 2/2 | pass |
| 22 | after_replay_before_persist → after_confirmed_before_client_write | 2/2 | pass |
| 22 | after_response_before_persist → after_request_written | 2/2 | pass |
| 22 | after_unknown_before_enqueue → after_request_written | 2/2 | pass |
| 22 | after_response_before_persist@1 | 1/1 | pass |
| 22 | after_op_created@2 | 1/1 | pass |
| 22 | after_confirmed_before_client_write → after_confirmed_before_client_write | 2/2 | pass |
| 22 | after_replay_before_persist → after_op_created | 2/2 | pass |
| 22 | after_response_before_persist → after_probe_enqueued | 2/2 | pass |
| 22 | after_response_before_persist → after_absent_before_replay | 2/2 | pass |
| 22 | probe_response_before_persist → after_absent_before_replay | 2/2 | pass |
| 22 | after_request_written → after_unknown_before_enqueue | 2/2 | pass |
| 22 | after_unknown_before_enqueue@1 | 1/1 | pass |
| 22 | after_request_written → after_probe_enqueued | 2/2 | pass |
| 22 | after_response_before_persist → after_response_before_persist | 2/2 | pass |
| 22 | after_replay_before_persist@2 | 1/1 | pass |
| 22 | probe_claimed_before_http → after_op_created | 2/2 | pass |
| 22 | after_absent_before_replay → after_request_written | 2/2 | pass |
| 22 | probe_claimed_before_http → after_inflight_before_send | 2/2 | pass |
| 22 | probe_response_before_persist@1 | 1/1 | pass |
| 22 | after_confirmed_before_client_write@2 | 1/1 | pass |
| 22 | probe_claimed_before_http → probe_response_before_persist | 2/2 | pass |
| 33 | after_request_written → after_request_written | 2/2 | pass |
| 33 | probe_claimed_before_http → after_replay_before_persist | 2/2 | pass |
| 33 | after_absent_before_replay@1 | 1/1 | pass |
| 33 | after_confirmed_before_client_write → after_inflight_before_send | 2/2 | pass |
| 33 | after_request_written → after_op_created | 2/2 | pass |
| 33 | after_op_created@2 | 1/1 | pass |
| 33 | probe_response_before_persist → after_replay_before_persist | 2/2 | pass |
| 33 | after_confirmed_before_client_write → after_absent_before_replay | 2/2 | pass |
| 33 | after_replay_before_persist → after_unknown_before_enqueue | 2/2 | pass |
| 33 | after_replay_before_persist → after_confirmed_before_client_write | 2/2 | pass |
| 33 | probe_claimed_before_http → after_request_written | 2/2 | pass |
| 33 | after_inflight_before_send → after_absent_before_replay | 2/2 | pass |
| 33 | after_op_created → after_absent_before_replay | 2/2 | pass |
| 33 | after_inflight_before_send → after_request_written | 2/2 | pass |
| 33 | probe_response_before_persist@1 | 1/1 | pass |
| 33 | after_response_before_persist → probe_response_before_persist | 2/2 | pass |
| 33 | after_response_before_persist → after_replay_before_persist | 2/2 | pass |
| 33 | after_inflight_before_send → probe_claimed_before_http | 2/2 | pass |
| 33 | after_probe_enqueued → after_absent_before_replay | 2/2 | pass |
| 33 | after_replay_before_persist@1 | 1/1 | pass |
| 33 | after_response_before_persist → after_request_written | 2/2 | pass |
| 33 | after_unknown_before_enqueue → after_op_created | 2/2 | pass |
| 33 | after_probe_enqueued → after_probe_enqueued | 2/2 | pass |
| 33 | after_inflight_before_send → after_inflight_before_send | 2/2 | pass |
| 33 | probe_claimed_before_http → after_op_created | 2/2 | pass |
| 33 | after_response_before_persist → after_inflight_before_send | 2/2 | pass |
| 33 | probe_response_before_persist → after_response_before_persist | 2/2 | pass |
| 33 | after_absent_before_replay → after_absent_before_replay | 2/2 | pass |
| 33 | after_op_created → after_op_created | 2/2 | pass |
| 33 | after_probe_enqueued → after_request_written | 2/2 | pass |
| 33 | after_request_written → after_probe_enqueued | 2/2 | pass |
| 33 | after_replay_before_persist → after_request_written | 2/2 | pass |
| 33 | after_op_created@1 | 1/1 | pass |
| 33 | after_probe_enqueued → probe_response_before_persist | 2/2 | pass |
| 33 | after_confirmed_before_client_write → after_probe_enqueued | 2/2 | pass |
| 33 | after_absent_before_replay → after_inflight_before_send | 2/2 | pass |
| 33 | after_replay_before_persist → after_absent_before_replay | 2/2 | pass |
| 33 | probe_response_before_persist → after_absent_before_replay | 2/2 | pass |
| 33 | after_inflight_before_send → after_probe_enqueued | 2/2 | pass |
| 33 | after_replay_before_persist@2 | 1/1 | pass |
| 33 | after_absent_before_replay → after_replay_before_persist | 2/2 | pass |
| 33 | after_absent_before_replay → after_unknown_before_enqueue | 2/2 | pass |
| 33 | after_inflight_before_send → after_replay_before_persist | 2/2 | pass |
| 33 | after_response_before_persist@1 | 1/1 | pass |
| 33 | after_request_written → after_response_before_persist | 2/2 | pass |
| 33 | after_confirmed_before_client_write → probe_response_before_persist | 2/2 | pass |
| 33 | after_inflight_before_send → after_unknown_before_enqueue | 2/2 | pass |
| 33 | after_absent_before_replay → after_confirmed_before_client_write | 2/2 | pass |
| 33 | after_replay_before_persist → after_response_before_persist | 2/2 | pass |
| 33 | after_op_created → after_confirmed_before_client_write | 2/2 | pass |
| 33 | after_response_before_persist → after_op_created | 2/2 | pass |
| 33 | after_op_created → after_request_written | 2/2 | pass |
| 33 | after_confirmed_before_client_write@2 | 1/1 | pass |
| 33 | after_unknown_before_enqueue → after_confirmed_before_client_write | 2/2 | pass |
| 33 | after_response_before_persist → after_unknown_before_enqueue | 2/2 | pass |
| 33 | probe_claimed_before_http@2 | 1/1 | pass |
| 33 | after_probe_enqueued@1 | 1/1 | pass |
| 33 | probe_response_before_persist → after_confirmed_before_client_write | 2/2 | pass |
| 33 | after_confirmed_before_client_write@1 | 1/1 | pass |
| 33 | after_probe_enqueued → after_response_before_persist | 2/2 | pass |
| 33 | after_replay_before_persist → probe_response_before_persist | 2/2 | pass |
| 33 | after_replay_before_persist → after_replay_before_persist | 2/2 | pass |
| 33 | after_absent_before_replay → after_response_before_persist | 2/2 | pass |
| 33 | probe_response_before_persist → after_unknown_before_enqueue | 2/2 | pass |
| 33 | after_absent_before_replay → after_request_written | 2/2 | pass |
| 33 | after_unknown_before_enqueue → after_response_before_persist | 2/2 | pass |
| 33 | after_op_created → after_unknown_before_enqueue | 2/2 | pass |
| 33 | after_request_written → after_absent_before_replay | 2/2 | pass |
| 33 | after_replay_before_persist → after_inflight_before_send | 2/2 | pass |
| 33 | probe_response_before_persist → after_probe_enqueued | 2/2 | pass |
| 33 | after_confirmed_before_client_write → after_request_written | 2/2 | pass |
| 33 | after_replay_before_persist → after_op_created | 2/2 | pass |
| 33 | probe_claimed_before_http → probe_claimed_before_http | 2/2 | pass |
| 33 | after_inflight_before_send → after_op_created | 2/2 | pass |
| 33 | after_unknown_before_enqueue → probe_response_before_persist | 2/2 | pass |
| 33 | after_request_written@2 | 1/1 | pass |
| 33 | after_unknown_before_enqueue → after_replay_before_persist | 2/2 | pass |
| 33 | after_confirmed_before_client_write → after_response_before_persist | 2/2 | pass |
| 33 | after_absent_before_replay → after_probe_enqueued | 2/2 | pass |
| 33 | probe_response_before_persist → after_op_created | 2/2 | pass |
| 33 | probe_claimed_before_http@1 | 1/1 | pass |
| 33 | after_probe_enqueued → after_confirmed_before_client_write | 2/2 | pass |
| 33 | after_response_before_persist → after_probe_enqueued | 2/2 | pass |
| 33 | after_inflight_before_send → after_confirmed_before_client_write | 2/2 | pass |
| 33 | after_unknown_before_enqueue → probe_claimed_before_http | 2/2 | pass |
| 33 | probe_claimed_before_http → after_confirmed_before_client_write | 2/2 | pass |
| 33 | after_op_created → after_response_before_persist | 2/2 | pass |
| 33 | after_inflight_before_send → after_response_before_persist | 2/2 | pass |
| 33 | after_request_written → after_unknown_before_enqueue | 2/2 | pass |
| 33 | after_response_before_persist → after_response_before_persist | 2/2 | pass |
| 33 | probe_claimed_before_http → after_unknown_before_enqueue | 2/2 | pass |
| 33 | after_unknown_before_enqueue → after_probe_enqueued | 2/2 | pass |
| 33 | after_request_written@1 | 1/1 | pass |
| 33 | after_unknown_before_enqueue@2 | 1/1 | pass |
| 33 | after_unknown_before_enqueue@1 | 1/1 | pass |
| 33 | probe_response_before_persist → probe_response_before_persist | 2/2 | pass |
| 33 | after_request_written → probe_claimed_before_http | 2/2 | pass |
| 33 | after_absent_before_replay → probe_response_before_persist | 2/2 | pass |
| 33 | after_confirmed_before_client_write → after_confirmed_before_client_write | 2/2 | pass |
| 33 | after_replay_before_persist → probe_claimed_before_http | 2/2 | pass |
| 33 | after_confirmed_before_client_write → after_op_created | 2/2 | pass |
| 33 | after_confirmed_before_client_write → after_unknown_before_enqueue | 2/2 | pass |
| 33 | probe_claimed_before_http → probe_response_before_persist | 2/2 | pass |
| 33 | after_absent_before_replay@2 | 1/1 | pass |
| 33 | after_inflight_before_send@2 | 1/1 | pass |
| 33 | probe_response_before_persist → probe_claimed_before_http | 2/2 | pass |
| 33 | after_probe_enqueued → probe_claimed_before_http | 2/2 | pass |
| 33 | after_probe_enqueued → after_unknown_before_enqueue | 2/2 | pass |
| 33 | after_op_created → after_probe_enqueued | 2/2 | pass |
| 33 | after_confirmed_before_client_write → probe_claimed_before_http | 2/2 | pass |
| 33 | probe_claimed_before_http → after_probe_enqueued | 2/2 | pass |
| 33 | after_inflight_before_send → probe_response_before_persist | 2/2 | pass |
| 33 | after_op_created → after_replay_before_persist | 2/2 | pass |
| 33 | after_request_written → after_inflight_before_send | 2/2 | pass |
| 33 | after_unknown_before_enqueue → after_unknown_before_enqueue | 2/2 | pass |
| 33 | after_op_created → after_inflight_before_send | 2/2 | pass |
| 33 | probe_claimed_before_http → after_inflight_before_send | 2/2 | pass |
| 33 | after_response_before_persist@2 | 1/1 | pass |
| 33 | after_probe_enqueued → after_replay_before_persist | 2/2 | pass |
| 33 | after_confirmed_before_client_write → after_replay_before_persist | 2/2 | pass |
| 33 | probe_claimed_before_http → after_absent_before_replay | 2/2 | pass |
| 33 | after_op_created → probe_claimed_before_http | 2/2 | pass |
| 33 | after_request_written → after_confirmed_before_client_write | 2/2 | pass |
| 33 | after_replay_before_persist → after_probe_enqueued | 2/2 | pass |
| 33 | probe_claimed_before_http → after_response_before_persist | 2/2 | pass |
| 33 | after_absent_before_replay → after_op_created | 2/2 | pass |
| 33 | after_unknown_before_enqueue → after_request_written | 2/2 | pass |
| 33 | probe_response_before_persist → after_request_written | 2/2 | pass |
| 33 | after_probe_enqueued@2 | 1/1 | pass |
| 33 | after_unknown_before_enqueue → after_absent_before_replay | 2/2 | pass |
| 33 | after_response_before_persist → probe_claimed_before_http | 2/2 | pass |
| 33 | after_probe_enqueued → after_inflight_before_send | 2/2 | pass |
| 33 | after_absent_before_replay → probe_claimed_before_http | 2/2 | pass |
| 33 | after_response_before_persist → after_absent_before_replay | 2/2 | pass |
| 33 | after_response_before_persist → after_confirmed_before_client_write | 2/2 | pass |
| 33 | after_request_written → probe_response_before_persist | 2/2 | pass |
| 33 | after_unknown_before_enqueue → after_inflight_before_send | 2/2 | pass |
| 33 | after_request_written → after_replay_before_persist | 2/2 | pass |
| 33 | probe_response_before_persist → after_inflight_before_send | 2/2 | pass |
| 33 | after_op_created → probe_response_before_persist | 2/2 | pass |
| 33 | after_inflight_before_send@1 | 1/1 | pass |
| 33 | after_probe_enqueued → after_op_created | 2/2 | pass |
| 33 | probe_response_before_persist@2 | 1/1 | pass |

Clean schedules passed: 429/429

Verified process exits: 792/792

| Mutant | Expected check | Result |
|---|---|---|
| timeout_is_failure | O2 | O5 probe/mutant-timeout is FAILED/not_applied with an effect; O2 probe/mutant-timeout produced 2 effects; I1 probe/mutant-timeout sent a request outside the permitted replay reservation |
| persist_after_send | O1 | O1 live/seed-11-stage-1-op-1 has an effect without a durable operation; O1 live/seed-11-stage-1-op-1 reached the bank without durable INFLIGHT |
| recover_as_failed | O5 | O5 ambiguous/seed-11-stage-1-op-1 is FAILED/not_applied with an effect |
| skip_scheduling | O3 | O3 probe/mutant-unscheduled is UNKNOWN without due entry or stream delivery |

Mutants caught: 4/4
