#!/bin/bash

echo "🔧 Testing Go Claude Build Process"
echo "=================================="

# Test dependencies
echo "📦 Checking dependencies..."
go mod tidy
if [ $? -ne 0 ]; then
    echo "❌ Failed to resolve dependencies"
    exit 1
fi
echo "✅ Dependencies OK"

# Test consolidated application build
echo ""
echo "🔧 Building consolidated Claude application..."
go build -o claude-app main.go
if [ $? -ne 0 ]; then
    echo "❌ Failed to build consolidated application"
    exit 1
fi
echo "✅ Consolidated application built successfully"

# Test Docker build
echo ""
echo "🐳 Testing Docker build..."
docker build -t claude-stream-test . > /dev/null 2>&1
if [ $? -ne 0 ]; then
    echo "⚠️  Docker build failed (this is expected if Docker is not available)"
else
    echo "✅ Docker build successful"
fi

# Show built files
echo ""
echo "📁 Built files:"
ls -la claude-app 2>/dev/null || echo "⚠️  Binary not found"

echo ""
echo "🎉 Build test completed!"
echo ""
echo "📋 Next steps:"
echo "   • Run PTY proxy mode: ./claude-app -mode=proxy"
echo "   • Run streaming server: ./claude-app -mode=server -port=8080"
echo "   • Use Docker: docker-compose up -d"
echo "   • Open frontend: open frontend-example.html"