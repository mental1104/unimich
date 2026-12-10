#!/usr/bin/ruby
# HTTPS 字节透传至 NAS 既有证书及统一登录入口；不读取 TLS 内容或私钥。
require 'socket'
Socket.tcp_server_loop('0.0.0.0', 443) do |client, _address|
  Thread.new(client) do |incoming|
    outgoing = nil
    begin
      outgoing = Socket.tcp('192.168.31.7', 443, connect_timeout: 10)
      # 两个方向分别透传，半关闭允许响应尾部完整返回。
      forward = Thread.new do
        begin
          IO.copy_stream(incoming, outgoing)
          outgoing.close_write
        rescue IOError, SystemCallError
          outgoing.close rescue nil
        end
      end
      IO.copy_stream(outgoing, incoming)
      incoming.close_write rescue nil
      forward.join
    rescue IOError, SystemCallError
      # 断线只关闭当前连接，由浏览器重新建立，避免泄漏请求内容。
    ensure
      incoming.close rescue nil
      outgoing.close rescue nil
    end
  end
end
