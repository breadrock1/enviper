package enviper_test

import (
	"errors"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/iamolegga/enviper"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"
)

type SliceConfig struct {
	Storage StorageConfig `mapstructure:"storage"`
}

type StorageConfig struct {
	S3 []S3Config `mapstructure:"s3"`
}

type S3Config struct {
	Address string `mapstructure:"address"`
	Port    int    `mapstructure:"port"`
}

func TestUnmarshalSlice(t *testing.T) {
	suite.Run(t, new(UnmarshalSliceSuite))
}

type UnmarshalSliceSuite struct {
	suite.Suite
	v   *viper.Viper
	env map[string]string
}

func (s *UnmarshalSliceSuite) SetupSuite() {
	s.loadEnvVars()
}
func (s *UnmarshalSliceSuite) SetupTest() {
	s.v = viper.New()
}

func (s *UnmarshalSliceSuite) TestSliceOfObjectsFromFile() {
	s.setupFileConfig()

	var c SliceConfig
	e := enviper.New(s.v)
	s.Nil(e.Unmarshal(&c))

	s.Require().Len(c.Storage.S3, 2)
	s.Equal("file-addr-0", c.Storage.S3[0].Address)
	s.Equal(9000, c.Storage.S3[0].Port)
	s.Equal("file-addr-1", c.Storage.S3[1].Address)
	s.Equal(9001, c.Storage.S3[1].Port)
}

func (s *UnmarshalSliceSuite) TestSliceOfObjectsOverriddenByEnvs() {
	s.setupFileConfig()
	s.setupEnvConfig()
	defer s.tearDownEnvConfig()

	var c SliceConfig
	e := enviper.New(s.v)
	e.SetEnvPrefix("PREF")
	s.Nil(e.Unmarshal(&c))

	// env vars reference slice elements by index: PREF_STORAGE_S3_<i>_<field>.
	// Index 0: address overridden by env, port stays from the config file.
	s.Require().Len(c.Storage.S3, 2)
	s.Equal("env-addr-0", c.Storage.S3[0].Address)
	s.Equal(9000, c.Storage.S3[0].Port)
	// Index 1: both address and port overridden by env.
	s.Equal("env-addr-1", c.Storage.S3[1].Address)
	s.Equal(9101, c.Storage.S3[1].Port)
}

func (s *UnmarshalSliceSuite) TestSliceOfObjectsEnvOnlyStaysEmpty() {
	s.setupEnvConfig()
	defer s.tearDownEnvConfig()

	var c SliceConfig
	e := enviper.New(s.v)
	e.SetEnvPrefix("PREF")
	s.Nil(e.Unmarshal(&c))

	// Known limitation, same as for maps: env vars can override slice elements
	// defined by the config file, but they cannot create the slice from scratch,
	// because the slice skeleton only exists after the config file is unmarshaled.
	s.Empty(c.Storage.S3)
}

func (s *UnmarshalSliceSuite) setupFileConfig() {
	cwd, _ := os.Getwd()
	s.v.AddConfigPath(cwd)
	s.v.SetConfigName("fixture_slice")
}

func (s *UnmarshalSliceSuite) setupEnvConfig() {
	for k, v := range s.env {
		if err := os.Setenv(k, v); err != nil {
			s.T().Error(err)
		}
	}
}

func (s *UnmarshalSliceSuite) tearDownEnvConfig() {
	for k := range s.env {
		if err := os.Unsetenv(k); err != nil {
			s.T().Error(err)
		}
	}
}

func (s *UnmarshalSliceSuite) loadEnvVars() {
	cwd, _ := os.Getwd()
	p := path.Join(cwd, "fixture_slice_env")
	bytes, err := os.ReadFile(p)
	if err != nil {
		s.T().Error(err)
	}
	content := string(bytes)
	raws := strings.Split(content, "\n")
	s.env = make(map[string]string, len(raws))
	for _, raw := range raws {
		if len(raw) == 0 {
			continue
		}
		pair := strings.Split(raw, "=")
		if len(pair) != 2 {
			s.T().Error(errors.New("invalid env fixtures"))
		}
		k := pair[0]
		v := pair[1]
		s.env[k] = v
	}
}
