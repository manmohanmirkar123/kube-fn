package builder

import (
	"fmt"
	"strings"
)

// RuntimeTemplate returns a Dockerfile template for the given runtime.
func RuntimeTemplate(runtime, handler string, port int) (string, error) {
	if port == 0 {
		port = 8080
	}
	switch {
	case strings.HasPrefix(runtime, "python"):
		version := "3.11"
		if strings.Contains(runtime, "3.12") {
			version = "3.12"
		}
		return pythonDockerfile(version, handler, port), nil
	case strings.HasPrefix(runtime, "nodejs"):
		version := "20"
		if strings.Contains(runtime, "18") {
			version = "18"
		}
		return nodeDockerfile(version, handler, port), nil
	case strings.HasPrefix(runtime, "go"):
		version := "1.22"
		if strings.Contains(runtime, "1.21") {
			version = "1.21"
		}
		return goDockerfile(version, handler, port), nil
	case strings.HasPrefix(runtime, "java"):
		version := "21"
		if strings.Contains(runtime, "17") {
			version = "17"
		}
		return javaDockerfile(version, handler, port), nil
	case strings.HasPrefix(runtime, "ruby"):
		return rubyDockerfile("3.2", handler, port), nil
	case strings.HasPrefix(runtime, "rust"):
		return rustDockerfile(handler, port), nil
	default:
		return "", fmt.Errorf("unsupported runtime: %q", runtime)
	}
}

func pythonDockerfile(version, handler string, port int) string {
	return fmt.Sprintf(`FROM python:%s-slim AS base
ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PORT=%d \
    FN_HANDLER=%s

WORKDIR /app

COPY requirements*.txt ./
RUN if [ -f requirements.txt ]; then pip install --no-cache-dir -r requirements.txt; fi && \
    pip install --no-cache-dir uvicorn[standard]

COPY . .

RUN printf '%%s\n' \
  'import importlib, json, os' \
  '_mod, _attr = os.environ.get("FN_HANDLER","app.handler").rsplit(".",1)' \
  '_fn = getattr(importlib.import_module(_mod), _attr)' \
  'async def _ok(sc,r,s):' \
  '    await s({"type":"http.response.start","status":200,"headers":[[b"content-type",b"application/json"]]})' \
  '    await s({"type":"http.response.body","body":b'"'"'{"status":"ok"}'"'"'})' \
  'async def app(sc,r,s):' \
  '    if sc.get("type")!="http": return' \
  '    p=sc.get("path","/")' \
  '    if p=="/healthz": return await _ok(sc,r,s)' \
  '    b=b""' \
  '    while True:' \
  '        m=await r()' \
  '        b+=m.get("body",b"")' \
  '        if not m.get("more_body"): break' \
  '    try: ev=json.loads(b) if b else {}' \
  '    except: ev={"body":b.decode("utf-8","replace")}' \
  '    ev.update({"method":sc.get("method","GET"),"path":p,"query":sc.get("query_string",b"").decode(),"headers":{k.decode():v.decode() for k,v in sc.get("headers",[])}})' \
  '    ctx={"function":os.environ.get("FN_HANDLER",""),"namespace":os.environ.get("FN_NAMESPACE","")}' \
  '    res=_fn(ev,ctx)' \
  '    if isinstance(res,dict):' \
  '        st=res.get("statusCode",200)' \
  '        rb=res.get("body","")' \
  '        rb=rb.encode() if isinstance(rb,str) else (json.dumps(rb).encode() if not isinstance(rb,bytes) else rb)' \
  '        hd=[[k.encode(),v.encode()] for k,v in res.get("headers",{}).items()]' \
  '        if not any(h[0]==b"content-type" for h in hd): hd.append([b"content-type",b"text/plain"])' \
  '    else: st,rb,hd=200,(str(res).encode() if res is not None else b""),[[b"content-type",b"text/plain"]]' \
  '    await s({"type":"http.response.start","status":st,"headers":hd})' \
  '    await s({"type":"http.response.body","body":rb})' \
  > /app/_server.py

RUN addgroup --system fn && adduser --system --group fn
USER fn

EXPOSE %d

HEALTHCHECK --interval=10s --timeout=5s --start-period=15s --retries=3 \
  CMD python -c "import urllib.request; urllib.request.urlopen('http://localhost:%d/healthz')"

CMD ["uvicorn", "_server:app", "--host", "0.0.0.0", "--port", "%d", "--workers", "1"]
`, version, port, handler, port, port, port)
}

func nodeDockerfile(version, handler string, port int) string {
	return fmt.Sprintf(`FROM node:%s-alpine AS deps
WORKDIR /app
COPY package*.json ./
RUN mkdir -p node_modules && \
    if [ -f package-lock.json ]; then npm ci --omit=dev; else npm install --omit=dev; fi

FROM node:%s-alpine AS runner
ENV NODE_ENV=production \
    PORT=%d

WORKDIR /app
COPY --from=deps /app/node_modules ./node_modules
COPY . .

RUN addgroup -S fn && adduser -S -G fn fn
USER fn

EXPOSE %d

HEALTHCHECK --interval=10s --timeout=5s --start-period=5s --retries=3 \
  CMD wget -qO- http://localhost:%d/healthz || exit 1

CMD ["node", "index.js"]
`, version, version, port, port, port)
}

func goDockerfile(version, handler string, port int) string {
	return fmt.Sprintf(`FROM golang:%s-alpine AS builder
ENV CGO_ENABLED=0 GOOS=linux GOARCH=amd64
WORKDIR /src
COPY go.mod ./
COPY go.su[m] ./
RUN go mod download
COPY . .
RUN go build -ldflags="-s -w" -o /app/fn .

FROM gcr.io/distroless/static-debian12:nonroot AS runner
ENV PORT=%d
COPY --from=builder /app/fn /fn
EXPOSE %d
HEALTHCHECK --interval=10s --timeout=5s --start-period=5s --retries=3 \
  CMD ["/fn", "-healthcheck"]
ENTRYPOINT ["/fn"]
`, version, port, port)
}

func javaDockerfile(version, handler string, port int) string {
	return fmt.Sprintf(`FROM maven:3-eclipse-temurin-%s AS builder
WORKDIR /build
COPY pom.xml .
RUN mvn dependency:go-offline -B
COPY src ./src
RUN mvn package -DskipTests -B

FROM eclipse-temurin:%s-jre-alpine AS runner
ENV PORT=%d \
    JAVA_OPTS="-XX:MaxRAMPercentage=75.0 -XX:+UseContainerSupport -XX:+ExitOnOutOfMemoryError"
WORKDIR /app
COPY --from=builder /build/target/*.jar app.jar

RUN addgroup -S fn && adduser -S fn -G fn
USER fn

EXPOSE %d
HEALTHCHECK --interval=15s --timeout=10s --start-period=30s --retries=3 \
  CMD wget -qO- http://localhost:%d/healthz || exit 1

ENTRYPOINT ["sh", "-c", "exec java $JAVA_OPTS -jar app.jar"]
`, version, version, port, port, port)
}

func rubyDockerfile(version, handler string, port int) string {
	return fmt.Sprintf(`FROM ruby:%s-slim AS builder
RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY Gemfile Gemfile.lock ./
RUN sed -i '/^BUNDLED WITH/{N;d}' Gemfile.lock && \
    bundle install --jobs=4 --retry=3

FROM ruby:%s-slim AS runner
ENV PORT=%d RAILS_ENV=production RACK_ENV=production
WORKDIR /app
COPY --from=builder /usr/local/bundle /usr/local/bundle
COPY . .

RUN groupadd --system fn && useradd --system --gid fn --no-create-home fn
USER fn

EXPOSE %d
CMD ["bundle", "exec", "puma", "-b", "tcp://0.0.0.0:%d"]
`, version, version, port, port, port)
}

func rustDockerfile(handler string, port int) string {
	return fmt.Sprintf(`FROM rust:1.85-alpine AS builder
RUN apk add --no-cache musl-dev
WORKDIR /app
COPY Cargo.toml Cargo.lock ./
RUN mkdir src && echo 'fn main(){}' > src/main.rs && cargo build --release && rm -rf src
COPY src ./src
RUN touch src/main.rs && cargo build --release

FROM gcr.io/distroless/static-debian12:nonroot
ENV PORT=%d
COPY --from=builder /app/target/release/%s /app
EXPOSE %d
ENTRYPOINT ["/app"]
`, port, handler, port)
}
