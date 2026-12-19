require 'minitest/autorun'
require 'tmpdir'
require_relative 'ios-build'

class UnimichIOSBuildTests < Minitest::Test
  def setup
    @root = File.realpath(Dir.mktmpdir('unimich-build-tests-'))
    FileUtils.mkdir_p([File.join(@root, 'ios/Unimich'), File.join(@root, 'ios/UnimichTests'), File.join(@root, 'bin')])
    File.write(File.join(@root, 'ios/Unimich/App.swift'), 'synthetic source')
    @keys = %w[PATH MOCK_CALLS MOCK_DEVICES MOCK_BUILD_SECONDS MOCK_TEST_SECONDS MOCK_BUILD_EXIT MOCK_XCODE_VERSION
               UNIMICH_IOS_MAX_BUILDS TMPDIR CLANG_MODULE_CACHE_PATH SWIFTPM_MODULECACHE_OVERRIDE SDKROOT]
    @saved = @keys.map { |k| [k, ENV[k]] }.to_h
    ENV['PATH'] = File.join(@root, 'bin') + ':' + ENV['PATH']
    ENV['MOCK_CALLS'] = File.join(@root, 'calls.jsonl')
    ENV['MOCK_DEVICES'] = File.join(@root, 'devices.json')
    ENV['UNIMICH_IOS_MAX_BUILDS'] = '2'
    # 系统 Ruby 的启动配置会查询 SDK；固定夹具值，防止再次调用被替换的 xcrun。
    ENV['SDKROOT'] = '/synthetic-sdk'
    File.write(ENV['MOCK_DEVICES'], '{}')
    File.write(File.join(@root, 'bin/xcodebuild'), <<~'RUBY')
      #!/usr/bin/env ruby
      require 'json'; require 'fileutils'
      if ARGV == ['-version']; puts ENV.fetch('MOCK_XCODE_VERSION', 'Xcode fixture-1'); exit; end
      option = ->(name) { n = ARGV.index(name); n && ARGV[n + 1] }
      dd = option.call('-derivedDataPath')
      started = Time.now.to_f
      event = { action: ARGV[0], args: ARGV, dd: dd, start: started,
                old_object: dd && File.exist?(File.join(dd, 'reuse.o')) }
      File.write(ENV.fetch('MOCK_CALLS') + '.started', Process.pid.to_s) if ARGV[0] == 'build-for-testing'
      sleep ENV.fetch('MOCK_BUILD_SECONDS', '0').to_f if ARGV[0] == 'build-for-testing'
      sleep ENV.fetch('MOCK_TEST_SECONDS', '0').to_f if ARGV[0] == 'test-without-building'
      if ARGV[0] == 'build-for-testing'
        FileUtils.mkdir_p(File.join(dd, 'Build/Products'))
        File.write(File.join(dd, "Build/Products/#{option.call('-scheme')}_fixture.xctestrun"), 'synthetic manifest')
        File.write(File.join(dd, 'reuse.o'), 'synthetic object')
      end
      result = option.call('-resultBundlePath'); FileUtils.mkdir_p(result) if result
      event[:finish] = Time.now.to_f
      File.open(ENV.fetch('MOCK_CALLS'), 'a') { |f| f.flock(File::LOCK_EX); f.puts JSON.generate(event) }
      exit ENV.fetch('MOCK_BUILD_EXIT', '0').to_i if ARGV[0] == 'build-for-testing'
    RUBY
    File.write(File.join(@root, 'bin/xcrun'), <<~'RUBY')
      #!/usr/bin/env ruby
      require 'json'; require 'securerandom'
      if ARGV[0] == '--sdk'; puts '27.2'; exit; end
      if ARGV[1..2] == ['list', 'runtimes']
        puts JSON.generate(runtimes: [{ isAvailable: true, version: '27.2', identifier: 'fixture.iOS-27-2' }]); exit
      end
      File.open(ENV.fetch('MOCK_DEVICES') + '.lock', 'a') do |lock|
        lock.flock(File::LOCK_EX)
        path = ENV.fetch('MOCK_DEVICES'); devices = JSON.parse(File.read(path))
        case ARGV[1]
        when 'list'; puts JSON.generate(devices: { fixture: devices.values })
        when 'create'
          id = SecureRandom.uuid.upcase
          devices[id] = { 'udid' => id, 'name' => ARGV[2], 'state' => 'Shutdown', 'isAvailable' => true }; puts id
        when 'boot'; devices.fetch(ARGV[2])['state'] = 'Booted'
        when 'shutdown'; devices.fetch(ARGV[2])['state'] = 'Shutdown'
        when 'delete'; devices.delete(ARGV[2])
        when 'bootstatus'
        else; abort 'Unexpected mock command'
        end
        File.write(path, JSON.generate(devices))
      end
    RUBY
    %w[xcrun xcodebuild].each { |name| File.chmod(0o700, File.join(@root, 'bin', name)) }
  end

  def teardown
    @saved.each { |k, v| v ? ENV[k] = v : ENV.delete(k) }
    FileUtils.rm_rf(@root)
  end

  def run_build(*args)
    capture_io { UnimichIOSBuild.new(args, repo: @root).run }
  end

  def calls
    File.exist?(ENV['MOCK_CALLS']) ? File.readlines(ENV['MOCK_CALLS']).map { |l| JSON.parse(l) } : []
  end

  def builds
    calls.select { |c| c['action'] == 'build-for-testing' }
  end

  def test_simulator_capacity_and_ownership
    builder = UnimichIOSBuild.new(['test'], repo: @root)
    devices = %w[a b c d].map do |id|
      [id, { udid: id, isAvailable: true, state: id == 'd' ? 'Shutdown' : 'Booted' }]
    end.to_h
    path = ENV.fetch('MOCK_DEVICES')
    File.write(path, JSON.generate(devices))
    state = ->(id) { JSON.parse(File.read(path)).fetch(id).fetch('state') }
    builder.send(:with_simulator, 'a') {}
    assert_equal 'Booted', state.call('a')
    waits = 0
    builder.define_singleton_method(:sleep) do |_seconds|
      waits += 1
      raise 'queue stuck' if waits > 1
      raise 'fourth booted early' unless state.call('d') == 'Shutdown'
      devices['c'][:state] = 'Shutdown'
      File.write(path, JSON.generate(devices))
    end
    error = assert_raises(RuntimeError) do
      builder.send(:with_simulator, 'd') do
        assert_equal 'Booted', state.call('d')
        raise 'test failure'
      end
    end
    assert_equal 'test failure', error.message
    assert_equal 1, waits
    assert_equal 'Shutdown', state.call('d')
  end

  def test_finish_keeps_products_and_reuse_cancels_expiration
    run_build('build', '--session', 'finished')
    run_build('finish', '--session', 'finished')
    marker = File.join(@root, '.cache/ios/sessions/finished/.finished')
    assert File.file?(marker)
    run_build('test-built', '--session', 'finished')
    refute File.exist?(marker)
    assert_equal 1, builds.length
  end

  def test_switching_back_to_old_source_cannot_reuse_an_overwritten_app
    run_build('build', '--session', 'a')
    source = File.join(@root, 'ios/Unimich/App.swift')
    old = File.read(source)
    File.write(source, 'changed synthetic source')
    run_build('build', '--session', 'a', '--only-testing', 'UnimichUITests/Example')
    File.write(source, old)
    assert_raises(RuntimeError) { run_build('test-built', '--session', 'a') }
  end

  def test_ui_filters_use_the_ui_scheme_and_separate_manifest
    run_build('build', '--session', 'a')
    ui = ['--session', 'a', '--only-testing', 'UnimichUITests/SearchAcceptanceUITests/testConnectionPageWaitsForExplicitCheck']
    assert_raises(RuntimeError) { run_build('test-built', *ui) }
    run_build('test', *ui)
    assert_includes builds.last['args'], 'UnimichSearchUI'
    assert_includes calls.last['args'], File.join(builds.last['dd'], 'Build/Products/UnimichSearchUI_fixture.xctestrun')
    run_build('test-built', '--session', 'a')
    assert_includes calls.last['args'], File.join(builds.first['dd'], 'Build/Products/Unimich_fixture.xctestrun')
    assert_equal 2, builds.length
    run_build('test-built', *ui, '--only-testing', 'UnimichTests/First')
    assert_includes calls.last['args'], '-only-testing:UnimichTests/First'
  end

  def test_unchanged_tests_reuse_products_and_filters_do_not_limit_the_build
    run_build('test', '--session', 'a', '--only-testing', 'UnimichTests/First')
    run_build('test', '--session', 'a', '--only-testing', 'UnimichTests/Second')
    assert_equal 1, builds.length
    assert builds.first['args'].any? { |v| v.start_with?('ARCHS=') }
    assert_equal 2, calls.count { |c| c['action'] == 'test-without-building' }
    refute builds[0]['args'].any? { |v| v.start_with?('-only-testing:') }
    assert calls.last['args'].include?('-only-testing:UnimichTests/Second')
  end

  def test_source_changes_keep_incremental_objects_but_require_a_new_build
    run_build('build', '--session', 'a')
    File.write(File.join(@root, 'ios/Unimich/App.swift'), 'changed synthetic source')
    assert_raises(RuntimeError) { run_build('test-built', '--session', 'a') }
    run_build('test', '--session', 'a')
    assert_equal 2, builds.length
    assert_equal true, builds.last['old_object']
  end

  def test_toolchain_changes_clean_incompatible_products_before_compilation
    run_build('build', '--session', 'a')
    ENV['MOCK_XCODE_VERSION'] = 'Xcode fixture-2'
    run_build('build', '--session', 'a')
    assert_equal false, builds.last['old_object']
  end

  def test_platforms_and_sessions_do_not_share_a_build_database
    run_build('build', '--session', 'a')
    run_build('build', '--session', 'b')
    run_build('build', '--session', 'a', '--platform', 'device')
    assert_equal 3, builds.map { |c| c['dd'] }.uniq.length
    assert builds.all? { |c| c['dd'].start_with?(File.join(@root, '.cache/ios/sessions/')) }
    refute builds.any? { |build| build['args'].include?('CODE_SIGNING_ALLOWED=NO') }
  end

  def test_failed_build_cannot_be_reused
    ENV['MOCK_BUILD_EXIT'] = '42'
    assert_raises(RuntimeError) { run_build('build', '--session', 'a') }
    ENV.delete('MOCK_BUILD_EXIT')
    assert_raises(RuntimeError) { run_build('test-built', '--session', 'a') }
    assert_equal 1, builds.length
  end

  def test_clean_preserves_sources_other_sessions_shared_cache_and_results
    run_build('test', '--session', 'a')
    run_build('build', '--session', 'b')
    shared = File.join(@root, '.cache/ios/shared/keep'); File.write(shared, 'shared')
    run_build('clean', '--session', 'a')
    refute File.exist?(File.join(@root, '.cache/ios/sessions/a'))
    assert File.exist?(File.join(@root, '.cache/ios/sessions/b'))
    assert File.exist?(shared)
    assert File.exist?(File.join(@root, 'ios/Unimich/App.swift'))
    assert_equal 1, Dir.glob(File.join(@root, '.cache/ios/results/a/simulator/*.xcresult')).length
    assert_empty JSON.parse(File.read(ENV['MOCK_DEVICES']))
  end

  def test_result_retention_is_bounded
    3.times { run_build('test', '--session', 'a') }
    assert_equal 2, Dir.glob(File.join(@root, '.cache/ios/results/a/simulator/*.xcresult')).length
  end

  def test_result_retention_uses_time_across_unit_and_ui_bundle_names
    run_build('test', '--session', 'a')
    results = File.join(@root, '.cache/ios/results/a/simulator')
    older_ui = %w[ui-first.xcresult ui-second.xcresult].map { |name| File.join(results, name) }
    older_ui.each do |path|
      FileUtils.mkdir_p(path)
      File.utime(Time.at(1), Time.at(1), path)
    end
    run_build('test', '--session', 'a')
    retained = Dir.glob(File.join(results, '*.xcresult'))
    assert_equal 2, retained.length
    assert retained.none? { |path| older_ui.include?(path) }, 'Older UI names must not evict newer unit evidence.'
  end

  def test_session_path_traversal_is_rejected
    assert_raises(RuntimeError) { run_build('clean', '--session', '../source') }
    assert File.exist?(File.join(@root, 'ios/Unimich/App.swift'))
  end

  def spawn_build(session, *options, repo: @root)
    code = 'require ARGV.shift; UnimichIOSBuild.new(ARGV, repo: ENV.fetch("MOCK_REPO")).run'
    Process.spawn({ 'MOCK_REPO' => repo }, RbConfig.ruby, '-e', code, File.expand_path('ios-build.rb', __dir__),
                  options.empty? ? 'build' : 'test', '--session', session, *options,
                  out: File.join(@root, "#{session}-process.log"), err: [:child, :out])
  end

  def test_independent_sessions_compile_concurrently_with_bounded_slots
    ENV['MOCK_BUILD_SECONDS'] = '0.6'
    pids = %w[a b c].map { |s| spawn_build(s) }
    pids.each { |pid| assert Process.wait2(pid)[1].success? }
    assert_equal 3, builds.length
    events = builds.flat_map { |b| [[b['start'], 1], [b['finish'], -1]] }.sort
    active = 0; peak = 0
    events.each { |_, delta| active += delta; peak = [peak, active].max }
    assert_equal 2, peak
  end

  def test_same_session_is_serialized
    ENV['MOCK_BUILD_SECONDS'] = '0.3'
    pids = [spawn_build('a'), spawn_build('a')]
    pids.each { |pid| assert Process.wait2(pid)[1].success? }
    entries = builds.sort_by { |b| b['start'] }
    assert_operator entries[1]['start'], :>=, entries[0]['finish']
  end

  def test_same_physical_device_is_serialized_after_independent_builds
    ENV['MOCK_TEST_SECONDS'] = '0.4'
    pids = %w[a b].map { |s| spawn_build(s, '--platform', 'device', '--device', 'synthetic-ipad') }
    pids.each { |pid| assert Process.wait2(pid)[1].success? }
    entries = calls.select { |c| c['action'] == 'test-without-building' }.sort_by { |c| c['start'] }
    assert_equal 2, entries.length
    assert_operator entries[1]['start'], :>=, entries[0]['finish']
  end

  def test_linked_worktrees_share_device_locks_and_build_capacity
    git = [{ 'SDKROOT' => nil }, '/usr/bin/git', '-C', @root]
    Open3.capture3(*git, 'init', '-q')
    Open3.capture3(*git, 'add', 'ios')
    _, err, status = Open3.capture3(*git, '-c', 'user.name=Build Fixture', '-c', 'user.email=fixture@example.invalid',
                                  '-c', 'commit.gpgsign=false', '-c', 'core.hooksPath=/dev/null', 'commit', '-qm', 'synthetic build fixture')
    assert status.success?, err
    linked = File.join(@root, 'linked')
    _, err, status = Open3.capture3(*git, 'worktree', 'add', '-q', '--detach', linked)
    assert status.success?, err
    ENV['UNIMICH_IOS_MAX_BUILDS'] = '1'
    ENV['MOCK_BUILD_SECONDS'] = '0.3'
    ENV['MOCK_TEST_SECONDS'] = '0.6'
    options = ['--platform', 'device', '--device', 'synthetic-ipad']
    pids = [spawn_build('a', *options), spawn_build('b', *options, repo: linked)]
    pids.each { |pid| assert Process.wait2(pid)[1].success? }
    [builds, calls.select { |c| c['action'] == 'test-without-building' }].each do |entries|
      entries = entries.sort_by { |c| c['start'] }
      assert_equal 2, entries.length
      assert_operator entries[1]['start'], :>=, entries[0]['finish']
    end
  end

  def test_orphaned_compiler_keeps_the_session_lock_until_it_finishes
    ENV['MOCK_BUILD_SECONDS'] = '0.8'
    first = spawn_build('a')
    deadline = Time.now + 10
    until File.exist?(ENV['MOCK_CALLS'] + '.started')
      raise 'Mock compiler did not start.' if Time.now > deadline
      sleep 0.01
    end
    Process.kill('KILL', first); Process.wait(first)
    second = spawn_build('a')
    assert Process.wait2(second)[1].success?
    entries = builds.sort_by { |c| c['start'] }
    assert_equal 2, entries.length
    assert_operator entries[1]['start'], :>=, entries[0]['finish']
  end
end
