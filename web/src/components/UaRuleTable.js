// Copyright 2023 The casbin Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

import React from "react";
import {DeleteOutlined, DownOutlined, UpOutlined} from "@ant-design/icons";
import {Button, Col, Input, Row, Select, Table, Tooltip} from "antd";
import * as Setting from "../Setting";
import i18next from "i18next";

const {Option} = Select;

class UaRuleTable extends React.Component {
  constructor(props) {
    super(props);
    this.state = {
      classes: props,
    };
    if (this.props.table.length === 0) {
      this.restore();
    }
  }

  getDefaultRules() {
    if (this.props.kind === "webBotAuth") {
      return [
        {
          name: "Forged signature",
          operator: "is",
          value: "invalid",
        },
      ];
    }
    if (this.props.kind === "urlPath") {
      return [
        {
          name: "Example",
          operator: "contains",
          value: "/.git/config",
        },
      ];
    }
    return [
      {
        name: "Current User-Agent",
        operator: "equals",
        value: window.navigator.userAgent,
      },
    ];
  }

  isStatusOperator(operator) {
    return operator === "is" || operator === "is not";
  }

  updateTable(table) {
    this.props.onUpdateTable(table);
  }

  updateField(table, index, key, value) {
    table[index][key] = value;
    this.updateTable(table);
  }

  addRow(table) {
    const isPath = this.props.kind === "urlPath";
    const row = {
      name: isPath ? `New URL Path Rule - ${table.length}` : `New UA Rule - ${table.length}`,
      operator: isPath ? "contains" : "equals",
      value: "",
    };
    if (this.props.kind === "webBotAuth") {
      row.name = `New Web Bot Auth Rule - ${table.length}`;
      row.operator = "is";
      row.value = "verified";
    }
    if (table === undefined) {
      table = [];
    }

    table = Setting.addRow(table, row);
    this.updateTable(table);
  }

  deleteRow(table, i) {
    table = Setting.deleteRow(table, i);
    this.updateTable(table);
  }

  upRow(table, i) {
    table = Setting.swapRow(table, i - 1, i);
    this.updateTable(table);
  }

  downRow(table, i) {
    table = Setting.swapRow(table, i, i + 1);
    this.updateTable(table);
  }

  restore() {
    this.updateTable(this.getDefaultRules());
  }

  renderTable(table) {
    const columns = [
      {
        title: i18next.t("general:Name"),
        dataIndex: "name",
        key: "name",
        width: "180px",
        render: (text, record, index) => (
          <Input value={text} onChange={e => {
            this.updateField(table, index, "name", e.target.value);
          }} />
        ),
      },
      {
        title: i18next.t("rule:Operator"),
        dataIndex: "operator",
        key: "operator",
        width: "180px",
        render: (text, record, index) => (
          <Select value={text} virtual={false} style={{width: "100%"}} onChange={value => {
            if (this.props.kind === "webBotAuth" && this.isStatusOperator(value) !== this.isStatusOperator(text)) {
              table[index].value = this.isStatusOperator(value) ? "verified" : "";
            }
            this.updateField(table, index, "operator", value);
          }}>
            {
              this.props.kind === "webBotAuth" ? [
                {value: "is", text: i18next.t("rule:is")},
                {value: "is not", text: i18next.t("rule:is not")},
                {value: "is in", text: i18next.t("rule:is in")},
                {value: "is not in", text: i18next.t("rule:is not in")},
              ].map((item, index) => <Option key={index} value={item.value}>{item.text}</Option>) : [
                {value: "equals", text: i18next.t("rule:equals")},
                {value: "does not equal", text: i18next.t("rule:does not equal")},
                {value: "contains", text: i18next.t("rule:contains")},
                {value: "does not contain", text: i18next.t("rule:does not contain")},
                {value: "match", text: i18next.t("rule:regex match")},
              ].map((item, index) => <Option key={index} value={item.value}>{item.text}</Option>)
            }
          </Select>
        ),
      },
      {
        title: i18next.t("rule:Value"),
        dataIndex: "value",
        key: "value",
        render: (text, record, index) => this.props.kind === "webBotAuth" && this.isStatusOperator(record.operator) ? (
          <Select value={text} virtual={false} style={{width: "100%"}} onChange={value => {
            this.updateField(table, index, "value", value);
          }}>
            {
              [
                {value: "verified", text: i18next.t("rule:Verified")},
                {value: "invalid", text: i18next.t("rule:Invalid")},
                {value: "unsigned", text: i18next.t("rule:Unsigned")},
              ].map((item, index) => <Option key={index} value={item.value}>{item.text}</Option>)
            }
          </Select>
        ) : (
          <Input value={text} placeholder={this.props.kind === "webBotAuth" ? "id.casdoor.com, *.example.com" : ""} onChange={e => {
            this.updateField(table, index, "value", e.target.value);
          }} onBlur={e => {
            this.updateField(table, index, "value", e.target.value.replace(/\s+/g, " ").trim());
          }} />
        ),
      },
      {
        title: i18next.t("general:Action"),
        key: "action",
        width: "100px",
        render: (text, record, index) => (
          <div>
            <Tooltip placement="bottomLeft" title={"Up"}>
              <Button style={{marginRight: "5px"}} disabled={index === 0} icon={<UpOutlined />} size="small" onClick={() => this.upRow(table, index)} />
            </Tooltip>
            <Tooltip placement="topLeft" title={"Down"}>
              <Button style={{marginRight: "5px"}} disabled={index === table.length - 1} icon={<DownOutlined />} size="small" onClick={() => this.downRow(table, index)} />
            </Tooltip>
            <Tooltip placement="topLeft" title={"Delete"}>
              <Button icon={<DeleteOutlined />} size="small" onClick={() => this.deleteRow(table, index)} />
            </Tooltip>
          </div>
        ),
      },
    ];
    return (
      <Table rowKey="index" columns={columns} dataSource={table} size="middle" bordered pagination={false}
        title={() => (
          <div>
            {this.props.title}&nbsp;&nbsp;&nbsp;&nbsp;
            <Button style={{marginRight: "5px"}} type="primary" size="small" onClick={() => this.addRow(table)}>{i18next.t("general:Add")}</Button>
            <Button style={{marginRight: "5px"}} type="primary" size="small" onClick={() => this.restore()}>{i18next.t("general:Restore")}</Button>
          </div>
        )}
      />
    );
  }

  render() {
    return (
      <div>
        <Row style={{marginTop: "20px"}} >
          <Col span={24}>
            {
              this.renderTable(this.props.table)
            }
          </Col>
        </Row>
      </div>
    );
  }
}

UaRuleTable.defaultProps = {
  kind: "userAgent",
};

export default UaRuleTable;
