FROM node:22-alpine AS frontend
WORKDIR /app/frontend
RUN corepack enable && corepack prepare pnpm@11.25.0 --activate
COPY frontend/package.json frontend/pnpm-lock.yaml frontend/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY frontend/ ./
RUN pnpm build

FROM golang:1.24-alpine AS backend
WORKDIR /app
COPY go.mod ./
COPY backend/ backend/
COPY cmd/ cmd/
RUN CGO_ENABLED=0 go build -o /terralyze ./cmd/terralyze

FROM alpine:3.21 AS api
COPY --from=backend /terralyze /usr/local/bin/terralyze
ENV TERRALYZE_ADDR=0.0.0.0:8080
ENV TERRALYZE_SESSION_DIR=/tmp/terralyze-sessions
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/terralyze"]

FROM nginx:alpine AS web
COPY --from=frontend /app/frontend/dist/ /usr/share/nginx/html/
COPY deploy/nginx.conf /etc/nginx/conf.d/default.conf
EXPOSE 80
