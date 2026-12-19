#!/usr/bin/env ruby
# 会话私有构建目录配合系统文件锁；共享下载缓存不承担 App 的可写构建状态。
require 'digest'
require 'fileutils'
require 'find'
require 'json'
require 'open3'
require 'optparse'
require 'time'

class UnimichIOSBuild
  def initialize(argv, repo: File.expand_path('../..', __dir__))
    @repo = File.realpath(repo)
    @action = argv.shift || 'test'
    @options = { session: ENV['UNIMICH_BUILD_SESSION'] || ENV['CODEX_THREAD_ID'] || 'manual',
                 platform: 'simulator', jobs: ENV.fetch('UNIMICH_IOS_JOBS', '1'), only: [] }
    OptionParser.new do |p|
      p.on('--session ID') { |v| @options[:session] = v }
      p.on('--platform NAME') { |v| @options[:platform] = v }
      p.on('--device UDID') { |v| @options[:device] = v }
      p.on('--only-testing TEST') { |v| @options[:only] << v }
      p.on('--jobs N') { |v| @options[:jobs] = v }
    end.parse!(argv)
    raise 'Unexpected arguments.' unless argv.empty?
    raise 'Unknown iOS action.' unless %w[build test test-built clean finish].include?(@action)
    raise 'Invalid session ID.' unless @options[:session].match?(/\A[A-Za-z0-9._-]{1,100}\z/) && !%w[. ..].include?(@options[:session])
    raise 'Invalid platform.' unless %w[simulator device].include?(@options[:platform])
    raise 'Invalid job count.' unless @options[:jobs].match?(/\A[1-8]\z/)
    targets = @options[:only].map { |filter| filter.split('/').first }.uniq
    @scheme = targets.include?('UnimichUITests') ? 'UnimichSearchUI' : 'Unimich'
    @cache = File.join(@repo, '.cache/ios')
    @session = File.join(@cache, 'sessions', @options[:session])
    @platform = File.join(@session, @options[:platform])
    @dd = File.join(@platform, 'DerivedData')
    @packages = File.join(@session, 'SourcePackages')
    @shared = File.join(@cache, 'shared')
    @receipt = File.join(@platform, @scheme == 'Unimich' ? 'build.json' : 'build-ui.json')
    @held = []
    # linked worktree 共享主仓库的调度锁，避免跨工作区重复安装同一设备。
    common, _, status = Open3.capture3({ 'SDKROOT' => nil }, 'git', '-C', @repo, 'rev-parse', '--git-common-dir')
    common = File.expand_path(common.strip, @repo)
    coordination = status.success? && File.basename(common) == '.git' ? File.join(File.dirname(common), '.cache/ios') : @cache
    @locks = File.join(coordination, 'locks')
    FileUtils.mkdir_p([@platform, @shared, @locks])
    raise 'Repository cache must not be redirected outside the repository.' unless File.realpath(@cache) == @cache
  end

  def run
    locked(File.join(@locks, "session-#{@options[:session]}.lock")) do
      marker = File.join(@session, '.finished')
      if @action == 'finish'
        FileUtils.touch(marker)
        return
      end
      FileUtils.rm_f(marker)
      if @action == 'clean'
        # 只清理本会话的受管目录，不触及源码、其他会话或共享下载缓存。
        remove_owned_simulator
        FileUtils.rm_rf(@session)
        puts "Cleaned session cache: #{@options[:session]}"
        return
      end
      prepare_environment
      prepare_compatibility
      if @action == 'test-built'
        raise 'No compatible test products. Run ios build or ios test first.' unless reusable?
      elsif @action == 'build' || !reusable?
        build
      else
        puts 'Reusing matching test products.'
      end
      test if %w[test test-built].include?(@action)
    end
  end

  def simulator_command(device, command)
    raise 'Usage: sim-run UDID COMMAND [ARGS...]' if device.to_s.empty? || command.empty?
    device = device.upcase
    locked(File.join(@locks, "device-#{Digest::SHA256.hexdigest(device)}.lock")) do
      with_simulator(device) do
        ok = system({ 'SIMULATOR_UDID' => device }, [command.first, command.first], *command.drop(1))
        raise 'Simulator command failed.' unless ok
      end
    end
  end

  private

  def prepare_environment
    ENV['TMPDIR'] = File.join(@platform, 'tmp') + '/'
    ENV['CLANG_MODULE_CACHE_PATH'] = File.join(@shared, 'ModuleCache.noindex')
    ENV['SWIFTPM_MODULECACHE_OVERRIDE'] = File.join(@shared, 'SwiftPMModuleCache')
    FileUtils.mkdir_p([ENV['TMPDIR'], ENV['CLANG_MODULE_CACHE_PATH'], ENV['SWIFTPM_MODULECACHE_OVERRIDE']])
  end

  def capture(*args)
    out, err, status = Open3.capture3(*args, chdir: File.join(@repo, 'ios'))
    raise "Command failed: #{args.first}: #{err.strip}" unless status.success?
    out.strip
  end

  def source_digest
    digest = Digest::SHA256.new
    files = []
    %w[Unimich UnimichTests UnimichUITests Packages Unimich.xcodeproj].each do |name|
      root = File.join(@repo, 'ios', name)
      next unless File.exist?(root)
      Find.find(root) do |path|
        if File.directory?(path)
          Find.prune if %w[.git .build .swiftpm xcuserdata].include?(File.basename(path))
        elsif File.file?(path)
          files << path
        end
      end
    end
    %w[unimich docker/mac-development/ios-build.rb docker/mac-development/build-env.sh].each do |name|
      path = File.join(@repo, name)
      files << path if File.file?(path)
    end
    files.sort.each do |path|
      digest.update(path.delete_prefix(@repo) + "\0")
      File.open(path, 'rb') { |f| digest.update(f.read(1024 * 1024)) until f.eof? }
    end
    digest.hexdigest
  end

  def prepare_compatibility
    sdk = @options[:platform] == 'device' ? 'iphoneos' : 'iphonesimulator'
    @sdk_version = capture('xcrun', '--sdk', sdk, '--show-sdk-version')
    @architecture = @options[:platform] == 'device' ? 'arm64' : capture('uname', '-m')
    @compat = [@repo, capture('xcodebuild', '-version'), sdk, @sdk_version, 'Unimich', 'Debug', @architecture]
    old = read_json(File.join(@platform, 'compatibility.json'))
    if File.exist?(@dd) && old != @compat
      puts 'Cleaning incompatible previous build products.'
      FileUtils.rm_rf(@dd)
      FileUtils.rm_f(receipts)
    end
    write_json(File.join(@platform, 'compatibility.json'), @compat)
  end

  def receipts
    %w[build.json build-ui.json].map { |name| File.join(@platform, name) }
  end

  def reusable?
    receipt = read_json(@receipt)
    receipt && receipt['compatibility'] == @compat && receipt['source'] == source_digest && File.file?(receipt['manifest'])
  end

  def build
    before = source_digest
    # 两个方案共用应用二进制。即使编译中断，也不能在切回旧源码后复用被覆盖的产物。
    receipts.each do |path|
      FileUtils.rm_f(path) if path == @receipt || read_json(path)&.fetch('source', nil) != before
    end
    args = ['xcodebuild', 'build-for-testing', '-project', 'Unimich.xcodeproj', '-scheme', @scheme,
            '-configuration', 'Debug', '-destination', build_destination, '-jobs', @options[:jobs],
            '-derivedDataPath', @dd, '-clonedSourcePackagesDirPath', @packages,
            '-packageCachePath', File.join(@shared, 'PackageCache'), '-disableAutomaticPackageResolution',
            '-skipPackageUpdates', '-showBuildTimingSummary', 'ONLY_ACTIVE_ARCH=YES', "ARCHS=#{@architecture}"]
    # 保留 Xcode 默认的模拟器本地签名，登录会话需要钥匙串权限。
    with_slot { execute(args, File.join(@platform, 'build.log')) }
    raise 'Source changed during compilation. Rerun using an isolated worktree.' unless before == source_digest
    manifests = Dir.glob(File.join(@dd, "Build/Products/#{@scheme}_*.xctestrun"))
    raise 'Expected one test manifest.' unless manifests.length == 1
    write_json(@receipt, { 'source' => before, 'compatibility' => @compat, 'manifest' => manifests.first })
  end

  def build_destination
    return "platform=iOS,id=#{@options[:device]}" if @options[:platform] == 'device' && @options[:device]
    @options[:platform] == 'device' ? 'generic/platform=iOS' : 'generic/platform=iOS Simulator'
  end

  def test
    device = @options[:device] || simulator
    device = device.upcase if @options[:platform] == 'simulator'
    raise 'Device UDID required for physical-device tests.' if @options[:platform] == 'device' && !@options[:device]
    # 同一设备的安装与测试串行，避免一个聊天替换另一个聊天正在运行的 App。
    locked(File.join(@locks, "device-#{Digest::SHA256.hexdigest(device)}.lock")) do
      if @options[:platform] == 'simulator'
        with_simulator(device) { run_tests(device) }
      else
        run_tests(device)
      end
    end
  end

  # Serialize admission across worktrees, counting manual boots and transitions too.
  def with_simulator(device)
    owned = false
    waiting = false
    loop do
      ready = locked(File.join(@locks, 'simulator-admission.lock')) do
        devices = JSON.parse(capture('xcrun', 'simctl', 'list', 'devices', '--json')).fetch('devices').values.flatten
        target = devices.find { |d| d['udid'] == device }
        raise 'Simulator unavailable.' unless target && target['isAvailable']
        next true if target['state'] == 'Booted'
        next false unless target['state'] == 'Shutdown' && devices.count { |d| d['state'] != 'Shutdown' } < 3

        capture('xcrun', 'simctl', 'boot', device)
        owned = true
        true
      end
      break if ready
      warn 'Waiting for one of three simulator slots.' unless waiting
      waiting = true
      sleep 1
    end
    capture('xcrun', 'simctl', 'bootstatus', device, '-b')
    yield
  ensure
    capture('xcrun', 'simctl', 'shutdown', device) if owned
  end

  def run_tests(device)
    results = File.join(@cache, 'results', @options[:session], @options[:platform])
    FileUtils.mkdir_p(results)
    result = File.join(results, Time.now.utc.strftime('%Y%m%dT%H%M%S.%6N') + "-#{Process.pid}.xcresult")
    destination = "platform=#{@options[:platform] == 'device' ? 'iOS' : 'iOS Simulator'},id=#{device}"
    args = ['xcodebuild', 'test-without-building', '-derivedDataPath', @dd, '-xctestrun', read_json(@receipt).fetch('manifest'),
            '-destination', destination, '-parallel-testing-enabled', 'NO', '-resultBundlePath', result]
    args.concat(@options[:only].map { |name| "-only-testing:#{name}" })
    begin
      execute(args, File.join(@platform, 'test.log'))
    ensure
      # 默认仅保留最近两轮测试证据；发布验收证据另行导出。
      Dir.glob(File.join(results, '*.xcresult')).sort_by { |path| [File.mtime(path), path] }.reverse.drop(2).each { |p| FileUtils.rm_rf(p) }
    end
  end

  def simulator
    path = File.join(@session, 'simulator.json')
    saved = read_json(path)
    devices = JSON.parse(capture('xcrun', 'simctl', 'list', 'devices', '--json'))['devices'].values.flatten
    return saved['udid'] if saved && devices.any? { |d| d['udid'] == saved['udid'] && d['isAvailable'] != false }
    runtimes = JSON.parse(capture('xcrun', 'simctl', 'list', 'runtimes', '--json'))['runtimes']
    runtime = runtimes.find { |r| r['isAvailable'] && r['version'] == @sdk_version && r['identifier'].include?('.iOS-') }
    raise 'Matching iOS simulator runtime is not installed.' unless runtime
    id = capture('xcrun', 'simctl', 'create', "Unimich #{@options[:session]}",
                 'com.apple.CoreSimulator.SimDeviceType.iPhone-18-Pro', runtime['identifier'])
    write_json(path, { 'udid' => id, 'owned' => true, 'name' => "Unimich #{@options[:session]}" })
    id
  end

  def remove_owned_simulator
    saved = read_json(File.join(@session, 'simulator.json'))
    return unless saved && saved['owned'] && saved['udid'].match?(/\A[0-9A-Fa-f-]{36}\z/)
    devices = JSON.parse(capture('xcrun', 'simctl', 'list', 'devices', '--json'))['devices'].values.flatten
    device = devices.find { |d| d['udid'] == saved['udid'] && d['name'] == saved['name'] }
    return unless device
    capture('xcrun', 'simctl', 'shutdown', device['udid']) if device['state'] == 'Booted'
    capture('xcrun', 'simctl', 'delete', device['udid'])
  end

  def with_slot
    memory = capture('sysctl', '-n', 'hw.memsize').to_i
    count = Integer(ENV.fetch('UNIMICH_IOS_MAX_BUILDS', memory >= 16 * 1024**3 ? '2' : '1'))
    raise 'Invalid build concurrency limit.' unless (1..4).include?(count)
    started = Process.clock_gettime(Process::CLOCK_MONOTONIC)
    waiting = false
    loop do
      count.times do |n|
        lock = File.open(File.join(@locks, "build-slot-#{n}.lock"), 'a+')
        if lock.flock(File::LOCK_EX | File::LOCK_NB)
          begin
            @held << lock
            return yield
          ensure
            @held.delete(lock)
            lock.close
          end
        end
        lock.close
      end
      raise 'Timed out waiting for a build slot.' if Process.clock_gettime(Process::CLOCK_MONOTONIC) - started > 600
      puts 'Waiting for an available build slot.' unless waiting
      waiting = true
      sleep 0.2
    end
  end

  def locked(path)
    FileUtils.mkdir_p(File.dirname(path))
    File.open(path, 'a+') do |file|
      started = Process.clock_gettime(Process::CLOCK_MONOTONIC)
      waiting = false
      until file.flock(File::LOCK_EX | File::LOCK_NB)
        raise 'Timed out waiting for a session or device lock.' if Process.clock_gettime(Process::CLOCK_MONOTONIC) - started > 600
        puts 'Waiting for a session or device lock.' unless waiting
        waiting = true
        sleep 0.2
      end
      @held << file
      begin
        yield
      ensure
        @held.delete(file)
      end
    end
  end

  def execute(args, log)
    puts "#{args[1]}: #{log}"
    started = Process.clock_gettime(Process::CLOCK_MONOTONIC)
    # 子进程继承锁描述符；包装进程异常退出时，仍不会放行一个尚在运行的构建。
    descriptors = @held.each_with_object({}) { |f, h| h[f.fileno] = f.fileno }
    child = Process.spawn(*args, descriptors.merge(chdir: File.join(@repo, 'ios'), out: log, err: [:child, :out], pgroup: true))
    previous = %w[INT TERM].map { |signal| [signal, Signal.trap(signal) { Process.kill(signal, -child) rescue nil }] }
    _, status = Process.wait2(child)
    elapsed = Process.clock_gettime(Process::CLOCK_MONOTONIC) - started
    puts format('Completed in %.2f seconds.', elapsed)
    raise "#{args[1]} failed (#{status.exitstatus || status.termsig}). See #{log}" unless status.success?
  ensure
    previous.to_a.each { |signal, handler| Signal.trap(signal, handler) }
  end

  def read_json(path)
    JSON.parse(File.read(path)) if File.file?(path)
  end

  def write_json(path, value)
    FileUtils.mkdir_p(File.dirname(path))
    temporary = path + ".#{Process.pid}.tmp"
    File.write(temporary, JSON.pretty_generate(value))
    File.rename(temporary, path)
  end
end

if $PROGRAM_NAME == __FILE__
  begin
    if ARGV.first == 'sim-run'
      UnimichIOSBuild.new(['test']).simulator_command(ARGV[1], ARGV.drop(2))
    else
      UnimichIOSBuild.new(ARGV).run
    end
  rescue StandardError => e
    warn e.message
    exit 1
  end
end
