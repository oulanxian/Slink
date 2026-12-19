@echo off
REM Windows 开发运行脚本（go run 整个包）
REM SQLite 为纯 Go 实现，不需要 CGO / GCC / MinGW。
REM 前端需先构建：cd SlinkWeb && pnpm install && pnpm build
cd /d %~dp0

echo ========================================
echo 正在启动 Slink (开发模式)
echo ========================================
echo.

if "%SLINK_JWT_SECRET%"=="" (
    echo [提示] 未设置 SLINK_JWT_SECRET，后端会拒绝启动。
    echo 请先设置长随机串，例如：
    echo   set SLINK_JWT_SECRET=一串足够长的随机字符
    echo.
)

go run .

if %ERRORLEVEL% NEQ 0 (
    echo.
    echo [错误] 启动失败！
    echo.
    pause
    exit /b 1
)

pause
