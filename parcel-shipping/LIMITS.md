# Limits

A request sequence counts as broken when its last step hits one of the following:

- **crash**: the process dies or refuses connections
- **hang**: no complete response within 10 seconds
- **error**: any `5xx` response
- **slow**: the median of 5 sends of the same request is over 1 second

Wrong business results are out of scope for this benchmark.
