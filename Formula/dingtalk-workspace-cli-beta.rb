class DingtalkWorkspaceCliBeta < Formula
  desc "Automate DingTalk workspace tasks from the terminal (beta channel)"
  homepage "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli"
  version "1.0.73-beta.2"
  license "Apache-2.0"
  keg_only "it is the beta channel and conflicts with dingtalk-workspace-cli"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73-beta.2/dws-darwin-arm64.tar.gz"
      sha256 "6d9d0e374740c7a6fac491f3a8bde7cfa7c283e68013043fd22083431a783b67"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73-beta.2/dws-darwin-amd64.tar.gz"
      sha256 "7c401388cf89492e0013c00893c9609895f4862d2510703b316a8138e6b1bce7"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73-beta.2/dws-linux-arm64.tar.gz"
      sha256 "8cbc6ed4f3533744be95066cf5196ce70a0fdf3900b62db8fa42e115336d58b5"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73-beta.2/dws-linux-amd64.tar.gz"
      sha256 "1b2941daaa63feb9cbd2c6d2ace984ba30c13a61deebba0ab037c3b31fdb70cf"
    end
  end

  resource "skills" do
    url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73-beta.2/dws-skills.zip"
    sha256 "25ead8d5387b05b36c862022d34f48f6ed0ddf836cc3bcac36ac295cc9cffaa5"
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
