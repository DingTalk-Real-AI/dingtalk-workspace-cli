class DingtalkWorkspaceCliBeta < Formula
  desc "Automate DingTalk workspace tasks from the terminal (beta channel)"
  homepage "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli"
  version "1.0.75-beta.1"
  license "Apache-2.0"
  keg_only "it is the beta channel and conflicts with dingtalk-workspace-cli"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.75-beta.1/dws-darwin-arm64.tar.gz"
      sha256 "ac0d3d385ce5252422e70b17fb450201e1da61cdf77b081bf841206d98809163"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.75-beta.1/dws-darwin-amd64.tar.gz"
      sha256 "a64d9cc1b56e191d0dcada3da7a19861ce471a780e424710fb6a73a5ba3580f0"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.75-beta.1/dws-linux-arm64.tar.gz"
      sha256 "4324ba5e337660406403d27b5baef03cb509fac9f2209e959777ac0a1b99ee0b"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.75-beta.1/dws-linux-amd64.tar.gz"
      sha256 "4d67298e8f5a5a1dbe766398cea1b89988e56d1f24ad31630040f1fa1b4e5b9c"
    end
  end

  resource "skills" do
    url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.75-beta.1/dws-skills.zip"
    sha256 "646f6ee1212f58ba3fa68b79e13879261761d887213b26315b8369ea5c158249"
  end

  def install
    root = Dir["dws-*"].find { |entry| File.directory?(entry) } || "."
    binary = File.join(root, "dws")
    raise "binary not found: #{binary}" unless File.exist?(binary)

    libexec.install binary => "dws"
    bin.install_symlink libexec/"dws"

    %w[LICENSE NOTICE README.md CHANGELOG.md].each do |name|
      source = File.join(root, name)
      pkgshare.install source if File.exist?(source)
    end

    skill_dest = pkgshare/"skills"
    resource("skills").stage do
      skill_dest.install "multi"
    end
  end

  def caveats
    <<~EOS
      Agent Skills are bundled in #{pkgshare}/skills/multi.
      Run `dws skill setup` to install them into your Agent directories.
      This beta is keg-only. Add #{opt_bin} to PATH to use its `dws` binary.
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/dws version")
  end
end
