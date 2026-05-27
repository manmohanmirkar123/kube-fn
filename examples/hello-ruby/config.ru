require 'json'
run lambda { |env|
  return [200, { 'Content-Type' => 'application/json' }, ['{"status":"ok"}']] if env['PATH_INFO'] == '/healthz'
  [200, { 'Content-Type' => 'application/json' },
   [JSON.generate({ message: 'Hello from Ruby!', method: env['REQUEST_METHOD'] })]]
}
