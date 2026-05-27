package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/viper"
)

const (
	defaultConfigFile = "config.yaml"
	configDirName     = ".fn"
)

// Config holds all CLI configuration.
type Config struct {
	APIServer  string `mapstructure:"api-server" yaml:"api-server"`
	Namespace  string `mapstructure:"namespace" yaml:"namespace"`
	Context    string `mapstructure:"context" yaml:"context"`
	Kubeconfig string `mapstructure:"kubeconfig" yaml:"kubeconfig"`
	Token      string `mapstructure:"token" yaml:"token"`
	Registry   string `mapstructure:"registry" yaml:"registry"`
	Output     string `mapstructure:"output" yaml:"output"`
	TLSVerify  bool   `mapstructure:"tls-verify" yaml:"tls-verify"`
	ClusterDomain string `mapstructure:"cluster-domain" yaml:"cluster-domain"`
}

// DefaultConfig returns a Config with sensible defaults.
func DefaultConfig() Config {
	return Config{
		APIServer:     "http://localhost:8080",
		Namespace:     "default",
		Output:        "table",
		TLSVerify:     true,
		ClusterDomain: "cluster.local",
	}
}

// Load reads the config file and environment variables.
func Load(cfgFile string) (*Config, error) {
	if cfgFile != "" {
		viper.SetConfigFile(cfgFile)
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("cannot determine home directory: %w", err)
		}
		viper.AddConfigPath(filepath.Join(home, configDirName))
		viper.SetConfigName("config")
		viper.SetConfigType("yaml")
	}

	viper.SetEnvPrefix("FN")
	viper.AutomaticEnv()

	def := DefaultConfig()
	viper.SetDefault("api-server", def.APIServer)
	viper.SetDefault("namespace", def.Namespace)
	viper.SetDefault("output", def.Output)
	viper.SetDefault("tls-verify", def.TLSVerify)
	viper.SetDefault("cluster-domain", def.ClusterDomain)

	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return nil, fmt.Errorf("reading config: %w", err)
		}
	}

	var cfg Config
	if err := viper.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	return &cfg, nil
}

// Save writes the current viper config to the default config file.
func Save() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, configDirName)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return viper.WriteConfigAs(filepath.Join(dir, defaultConfigFile))
}

// Set writes a key/value into the config.
func Set(key, value string) error {
	viper.Set(key, value)
	return Save()
}

// ConfigFilePath returns the default config file path.
func ConfigFilePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, configDirName, defaultConfigFile)
}
