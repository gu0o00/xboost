package config

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strconv"

	"gopkg.in/yaml.v3"
	"xboost/internal/rules"
)

var errMappingDocument = errors.New("mapping settings require one plain YAML document without aliases or merges in the edited fields")

func RewriteMappingDocument(data []byte, next *Config) ([]byte, error) {
	expected, err := Decode(data)
	if err != nil {
		return nil, err
	}
	var doc, extra yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if decoder.Decode(&doc) != nil || !errors.Is(decoder.Decode(&extra), io.EOF) || len(doc.Content) != 1 {
		return nil, errMappingDocument
	}
	root := doc.Content[0]
	if !editableMap(root) {
		return nil, errMappingDocument
	}
	services := mappingValue(root, "service_ips")
	if services.Kind == 0 || services.Kind == yaml.ScalarNode && services.ShortTag() == "!!null" && services.Anchor == "" {
		services.Kind = yaml.MappingNode
		services.Tag = "!!map"
		services.Value = ""
		services.Style = 0
	}
	if !editableMap(services) {
		return nil, errMappingDocument
	}
	for _, key := range rules.Keys() {
		value := next.ServiceIP(key)
		if !setMappingScalar(mappingValue(services, key), "!!str", value) {
			return nil, errMappingDocument
		}
		expected.ServiceIPs[key] = value
	}
	for _, field := range []struct{ key, tag, value string }{
		{"akamai_cdn_ip", "!!str", next.AkamaiCDNIP},
		{"srv_block", "!!bool", strconv.FormatBool(next.SRVBlock)},
		{"ipv6_domain_filter", "!!bool", strconv.FormatBool(next.IPv6DomainFilter)},
	} {
		if !setMappingScalar(mappingValue(root, field.key), field.tag, field.value) {
			return nil, errMappingDocument
		}
	}
	expected.AkamaiCDNIP = next.AkamaiCDNIP
	expected.SRVBlock = next.SRVBlock
	expected.IPv6DomainFilter = next.IPv6DomainFilter
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&doc); err != nil {
		return nil, errMappingDocument
	}
	if err := encoder.Close(); err != nil {
		return nil, errMappingDocument
	}
	if got, err := Decode(out.Bytes()); err != nil || !reflect.DeepEqual(got, expected) {
		return nil, errMappingDocument
	}
	return out.Bytes(), nil
}

func editableMap(node *yaml.Node) bool {
	if node.Kind != yaml.MappingNode || node.Anchor != "" {
		return false
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		if key.Kind != yaml.ScalarNode || key.Anchor != "" || key.ShortTag() != "!!str" || key.Value == "<<" {
			return false
		}
	}
	return true
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	value := new(yaml.Node)
	node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
	return value
}

func setMappingScalar(node *yaml.Node, tag, value string) bool {
	if node.Anchor != "" || node.Kind != 0 && node.Kind != yaml.ScalarNode {
		return false
	}
	if node.ShortTag() != tag {
		node.Style = 0
	}
	node.Kind = yaml.ScalarNode
	node.Tag = tag
	node.Value = value
	return true
}
