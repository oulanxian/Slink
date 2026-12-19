@echo off
REM 快速启动脚本（开发模式，go run 整个包；正式部署请用 build.bat 编译或 Docker）
cd /d %~dp0

echo 正在启动 Slink...
if "%SLINK_JWT_SECRET%"=="" echo [提示] 未设置 SLINK_JWT_SECRET，后端会拒绝启动，请先 set 一个长随机串。

go run .

pause
