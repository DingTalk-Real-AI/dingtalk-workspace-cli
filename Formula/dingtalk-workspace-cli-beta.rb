class DingtalkWorkspaceCliBeta < Formula
  desc "Automate DingTalk workspace tasks from the terminal (beta channel)"
  homepage "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli"
  version "1.0.74-beta.1"
  license "Apache-2.0"
  keg_only "it is the beta channel and conflicts with dingtalk-workspace-cli"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.74-beta.1/dws-darwin-arm64.tar.gz"
      sha256 "f3f0a8c29b1cb04f3eb78284b22afa52218cf90e5cad3cddcde7573364545534"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.74-beta.1/dws-darwin-amd64.tar.gz"
      sha256 "5dcb916dadb60348acfc81fa09b614c548ca193dfa5b611feb835cc8d8aac330"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.74-beta.1/dws-linux-arm64.tar.gz"
      sha256 "2543dc0658e11f0804aeabae009a879a71edff863747158165b15afea6942b05"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.74-beta.1/dws-linux-amd64.tar.gz"
      sha256 "5fb7ce135f8bf5555a73a164877498f42a7984778a3cd78e01af36fdcc9d5159"
    end
  end

  resource "skills" do
    url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.74-beta.1/dws-skills.zip"
    sha256 "30b2808baf2f7dd54f5490b3094f0085e4eda996f25312da68eb803bdfc29415"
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
