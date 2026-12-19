.PHONY: build web test dev dev-wifi deploy-dev ssh logs copy-password

# 发布流程传入触发构建的标签. 本地构建选取当前提交上最高的 x.y.z 标签.
ifndef VITE_CAPYBARA_VERSION
export VITE_CAPYBARA_VERSION := $(shell git tag --points-at HEAD --sort=-version:refname 2>/dev/null | grep -E '^[0-9]+[.][0-9]+[.][0-9]+$$' | head -n 1)
endif

bin := build/capybara-linux-arm64
config := $(HOME)/Library/Application Support/Capybara/OpenWrt
guest := ssh -F /dev/null -o BatchMode=yes -o IdentitiesOnly=yes -o IdentityAgent=none -o StrictHostKeyChecking=yes -o 'UserKnownHostsFile="$(config)/known_hosts"' -o GlobalKnownHostsFile=/dev/null -i "$(config)/id_ed25519" -p 2222 root@127.0.0.1

# 在 Go 编译时嵌入 Vite 产物.
build: web
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w -X main.version=$$VITE_CAPYBARA_VERSION" -o $(bin) .

web: web/node_modules/.package-lock.json
	npm --prefix web run build

web/node_modules/.package-lock.json: web/package-lock.json web/package.json
	npm --prefix web ci

test: web
	npm --prefix web test
	go test -race ./...
	go vet ./...
	sh deploy/test.sh

dev: web/node_modules/.package-lock.json
	npm --prefix web run dev

dev-wifi: web/node_modules/.package-lock.json
	npm --prefix web run dev -- --mode wifi

deploy-dev: build
	sh deploy/install.sh $(bin)

ssh:
	$(guest)

logs:
	$(guest) 'logread -f -e capybara'

# 仅读取 UTM 初次安装时生成的本地凭据.
copy-password:
	@test -s "$(config)/root-password.txt"
	@tr -d '\r\n' < "$(config)/root-password.txt" | pbcopy
