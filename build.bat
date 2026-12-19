@echo off
REM Windows 编译脚本
REM SQLite 为纯 Go 实现（glebarez/sqlite），不需要 CGO / GCC / MinGW。
REM 注意：运行还需要前端构建产物 SlinkWeb\dist（见 README）。
cd /d %~dp0

echo 正在编译 Slink...
set CGO_ENABLED=0
go build -trimpath -ldflags="-s -w" -o slink.exe .

if %ERRORLEVEL% EQU 0 (
    echo.
    echo 编译成功！可执行文件: slink.exe
    echo 运行前请确保已构建前端（cd SlinkWeb ^&^& pnpm install ^&^& pnpm build）
    echo 并设置 SLINK_JWT_SECRET 长随机串，然后运行: slink.exe
) else (
    echo.
    echo 编译失败！请确认已安装 Go 并在 PATH 中。
)

pause
