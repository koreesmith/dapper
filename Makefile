VERSION ?= $(shell cat VERSION)
.PHONY: dev-ldap backend web build image test e2e e2e-import e2e-directories
dev-ldap: ; docker compose -f docker-compose.yml -f docker-compose.demo.yml up -d openldap  # the demo directory only (not Dapper)
backend:  ; cd backend && go run ./cmd/dapper
web:      ; cd web && npm run dev
build:    ; cd web && npm run build && cd ../backend && go build -ldflags "-X main.version=$(VERSION)" -o bin/dapper ./cmd/dapper
image:    ; docker build --build-arg VERSION=$(VERSION) -t dapper:$(VERSION) .
test: ; cd backend && go vet ./... && go test ./... && cd ../web && npm run build
e2e:  ; ./scripts/e2e.sh && ./scripts/e2e-unix.sh && ./scripts/e2e-groups.sh && ./scripts/e2e-gid.sh && ./scripts/e2e-security.sh && ./scripts/e2e-bulk.sh && ./scripts/e2e-ou.sh && ./scripts/e2e-photo.sh && ./scripts/e2e-password.sh && ./scripts/e2e-overlays.sh && ./scripts/e2e-server.sh
# Importing a domain from another server; needs only docker (builds its own images).
e2e-import: ; ./scripts/e2e-import.sh
# Upgrade from a real 2.1.0 install, then several directories (needs docker, and the v2.1.0 tag; runs the browser checks when scripts/browser has its modules).
e2e-directories: ; ./scripts/e2e-directories.sh
